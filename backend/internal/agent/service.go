package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"keel/internal/agent/refs"
	"keel/internal/agent/tools"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
	"keel/internal/platform/db"
	"keel/internal/platform/limits"
)

const (
	appName        = "keel"
	agentName      = "keel"
	maxTextRunes   = 4000
	maxAttachments = 5
	historySize    = 20                   // 帶給模型的最近訊息數
	titleRunes     = 20                   // 自動標題長度上限
	summaryEvery   = 10                   // 移出上下文範圍、尚未濃縮的訊息累積到 10 則時濃縮一次摘要
	summaryBatch   = 200                  // 一次濃縮最多帶入的訊息數
	summaryRunes   = 600                  // 摘要長度上限（防止模型輸出過長）
	maxLLMCalls    = limits.ReplyLLMCalls // 一次回覆最多的模型呼叫次數，避免模型一直呼叫工具
	sideCallTime   = 30 * time.Second
	replyTimeout   = 3 * time.Minute // 一次回覆（含所有模型與工具呼叫）的時間上限
)

// Delta 是串流中的一段模型文字。
type Delta struct{ Text string }

// ReplyResult 是一次回覆保存的使用者訊息與 assistant 訊息。
// 回覆失敗（err 不為 nil）但已建立或修改草稿時，AssistantMessage 是保存的「回覆中斷」訊息，
// 帶有這些草稿的 ID；沒有保存時 AssistantMessage.ID 為 uuid.Nil。
// Model 是這次回覆實際使用的模型，一取得就設定，回覆失敗時也有值。
type ReplyResult struct {
	UserMessage, AssistantMessage chat.Message
	Model                         string
	// Shown 是這次回覆要顯示成卡片的事件（同 assistant 訊息的 event_ids）；
	// Affected 是影響的所有事件（含捨棄的草稿），前端據此重新讀取。成功與失敗都會設定。
	Shown, Affected []uuid.UUID
}

// interruptedText 是回覆中途失敗、但已有草稿時保存的 assistant 訊息內容。
const interruptedText = "回覆中斷，已建立或修改的草稿如下，請到草稿頁確認。"

// 模型只呼叫工具、沒有輸出文字時保存的內容；有草稿時再加上 emptyDraftsText。
const (
	emptyReplyText  = "已完成。"
	emptyDraftsText = "請到草稿頁確認。"
)

// turnSeparator 分隔不同次模型呼叫的文字。
const turnSeparator = "\n\n"

// Service 產生 AI 回覆。使用者身分只來自 Reply 的 uid（登入身分），工具一律綁定該使用者。
type Service struct {
	Pool        *pgxpool.Pool
	Models      *Models // 回覆用對話保存的模型（不在清單時用預設），標題與摘要固定用預設模型
	Chat        *chat.Service
	Attachments *chat.AttachmentService
	NewToolbox  func(uid, messageID uuid.UUID) *tools.Toolbox
	Now         func() time.Time
	// ReplyTimeout 是一次回覆的時間上限；0 表示預設 3 分鐘。
	ReplyTimeout time.Duration
	// DailyTokenLimit 是每位使用者每天（Asia/Taipei 換日）的 token 上限，0 表示不限制；
	// nil 時依 KEEL_AI_DAILY_TOKENS（見 DailyTokenLimitFromEnv，預設 1,000,000）。
	DailyTokenLimit *int64
	envLimitOnce    sync.Once
	envLimit        int64
	envLimitErr     error

	// 背景的標題與摘要工作。closing 與 bg.Add 由 mu 一起保護：關機開始後不再啟動新的背景工作，
	// bg.Wait 才不會與 bg.Add 同時發生。背景工作使用 bgCtx，關機逾時時以 bgCancel 取消。
	mu       sync.Mutex
	closing  bool
	bg       sync.WaitGroup
	bgCtx    context.Context
	bgCancel context.CancelFunc
}

// Reply 保存使用者訊息後呼叫模型，回覆完成才保存 assistant 訊息。
// emit 以同步方式收到模型的文字片段（只有文字）。
// 模型或 runner 失敗時回傳錯誤，不保存模型的部分文字；若已建立或修改草稿，另保存「回覆中斷」訊息連到草稿（見 ReplyResult）。
// 工具錯誤由 ADK 以錯誤結果交給模型，不會中止回覆。
func (s *Service) Reply(ctx context.Context, uid, convID uuid.UUID, text string, attachmentIDs []uuid.UUID, emit func(Delta)) (ReplyResult, error) {
	return s.ReplyStream(ctx, uid, convID, text, attachmentIDs, nil, emit)
}

// ReplyStream 同 Reply；使用者訊息保存後、呼叫模型前會先以 onUser 通知（可為 nil）。
// 驗證錯誤與使用者訊息保存失敗都在 onUser 之前回傳，所以呼叫端可據此決定是否已開始串流。
func (s *Service) ReplyStream(ctx context.Context, uid, convID uuid.UUID, text string, attachmentIDs []uuid.UUID, onUser func(chat.Message), emit func(Delta)) (ReplyResult, error) {
	var res ReplyResult
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxTextRunes {
		return res, apperr.Invalid("text", "訊息不得超過 4,000 字")
	}
	if len(attachmentIDs) > maxAttachments {
		return res, apperr.Invalid("attachment_ids", "每則訊息最多 5 個附件")
	}
	if text == "" && len(attachmentIDs) == 0 {
		return res, apperr.Invalid("text", "請輸入訊息或附加圖片")
	}
	if emit == nil {
		emit = func(Delta) {}
	}

	conv, err := s.Chat.GetConversation(ctx, uid, convID)
	if err != nil {
		return res, err
	}
	// 每日用量上限在保存使用者訊息與呼叫模型之前檢查：超過時不留下沒有回覆的訊息。
	if err := s.checkDailyLimit(ctx, uid); err != nil {
		return res, err
	}
	var atts []chat.LoadedAttachment
	if len(attachmentIDs) > 0 {
		if s.Attachments == nil {
			return res, errors.New("agent: 未設定附件儲存")
		}
		if atts, err = s.Attachments.Load(ctx, uid, attachmentIDs); err != nil {
			return res, err
		}
	}

	// 對話的模型已移出清單時改用預設模型，並在保存使用者訊息的同一交易內更新對話。
	res.Model = s.Models.Resolve(conv.Model)
	llm, ok := s.Models.Get(res.Model)
	if !ok {
		return res, ErrModelNotConfigured
	}

	// 使用者訊息在自己的交易中提交後才呼叫模型，模型失敗時訊息仍保存。
	var history []chat.Message
	var hc historyContext
	var insts []chat.Instruction
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		if res.Model != conv.Model {
			if err = chat.SetConversationModel(ctx, tx, convID, res.Model); err != nil {
				return err
			}
		}
		if history, err = chat.RecentMessages(ctx, tx, convID, historySize); err != nil {
			return err
		}
		// 引用的食品要在保存使用者訊息之前確認還在：失敗時不寫入、不呼叫模型。
		if err = checkMentions(ctx, tx, text); err != nil {
			return err
		}
		if hc, err = loadHistoryContext(ctx, tx, history); err != nil {
			return err
		}
		if insts, err = chat.ActiveInstructions(ctx, tx); err != nil {
			return err
		}
		res.UserMessage, err = chat.AppendMessage(ctx, tx, uid, convID, "user", text, attachmentIDs, nil, "")
		return err
	})
	if err != nil {
		return res, err
	}

	if onUser != nil {
		onUser(res.UserMessage)
	}

	tb := s.NewToolbox(uid, res.UserMessage.ID)
	tb.UserID = uid
	tb.MessageID = res.UserMessage.ID
	tb.ConversationID = convID
	tb.Refs = refs.New(convID, uid)
	tb.Attachments = s.Attachments
	tb.CurrentAttachments = attachmentIDs
	tb.Now = s.now

	start := time.Now()
	// 分類與帳戶帶進系統提示，模型記帳時不必先呼叫查詢工具。
	cats, err := tb.ListCategories(ctx, tools.ListCategoriesArgs{})
	if err != nil {
		return res, err
	}
	accts, err := tb.ListAccounts(ctx, tools.NoArgs{})
	if err != nil {
		return res, err
	}
	dir := directory{Categories: cats.Categories, Accounts: accts.Accounts}
	in, err := s.encodeInputs(ctx, uid, tb.Refs, &dir, conv.Summary, text, history, hc, atts)
	if err != nil {
		return res, err
	}
	// 系統提示列出的分類與帳戶視為已輸出：與提示同取自 dir，所以兩者一致。
	tb.Refs.PreShow(dir.codes()...)
	prompt := systemPrompt(clock.TodayTaipei(s.now()), insts, in.summary, dir)
	timeout := s.ReplyTimeout
	if timeout <= 0 {
		timeout = replyTimeout
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	final, calls, err := s.run(rctx, uid, llm, tb, prompt, in.history, userContent(in.text, in.refs, atts, in.attachments), emit)
	// 工具額外發出的模型呼叫（營養查詢）與回覆的呼叫一起記錄，成功或失敗都算。
	calls = append(calls, tb.SideCalls()...)
	cancel()
	res.Shown, res.Affected = tb.Shown, tb.Affected
	keep := context.WithoutCancel(ctx)
	if err != nil {
		log.Printf("agent reply conversation=%s code=%s duration=%s", convID, errCode(err), time.Since(start).Round(time.Millisecond))
		// 工具在各自的交易中已提交：回覆失敗時仍以固定文字的 assistant 訊息連到這些草稿，
		// 讓使用者看得到、重試時不會重複建立。不保存模型的部分文字。
		if len(tb.Shown) > 0 {
			serr := db.WithUserTx(keep, s.Pool, uid, func(tx pgx.Tx) error {
				var err error
				res.AssistantMessage, err = chat.AppendMessage(keep, tx, uid, convID, "assistant", interruptedText, nil, tb.Shown, "")
				return err
			})
			if serr != nil {
				log.Printf("agent reply conversation=%s store_interrupted code=%s", convID, errCode(serr))
			}
		}
		// 已發生的模型呼叫照樣記錄用量；有「回覆中斷」訊息時連到它。
		s.storeReplyUsage(keep, uid, convID, &res, calls)
		// 附件已保存：背景補上圖片描述（同樣受每日上限限制），重試時才有描述可用。
		if len(atts) > 0 {
			s.goBackground(convID, func(bctx context.Context) {
				s.describeMissing(bctx, uid, convID, atts)
			})
		}
		return res, err
	}
	log.Printf("agent reply conversation=%s code=ok duration=%s", convID, time.Since(start).Round(time.Millisecond))
	final = stripToolContext(stripDraftList(final))
	if strings.TrimSpace(final) == "" {
		final = emptyReplyText
		if len(tb.Shown) > 0 {
			final += emptyDraftsText
		}
	}

	// 模型已完成：用戶端此時斷線也要保存 assistant 訊息與它建立的草稿 ID。
	err = db.WithUserTx(keep, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		res.AssistantMessage, err = chat.AppendMessage(keep, tx, uid, convID, "assistant", final, nil, tb.Shown, tb.ToolContext())
		return err
	})
	if err != nil {
		log.Printf("agent reply conversation=%s store_assistant code=%s", convID, errCode(err))
		return res, err
	}
	s.storeReplyUsage(keep, uid, convID, &res, calls)

	// 標題與摘要是額外的模型呼叫，在背景執行，不延遲回覆；失敗只記錄錯誤代碼。
	needTitle := conv.Title == ""
	first := chat.PlainText(firstUserText(history, text))
	latest := res.AssistantMessage.Seq
	needSummary := latest-historySize-conv.SummaryUpto >= summaryEvery
	if needTitle || needSummary || len(atts) > 0 {
		s.goBackground(convID, func(bctx context.Context) {
			if needTitle {
				s.generateTitle(bctx, uid, convID, first)
			}
			if needSummary {
				s.summarize(bctx, uid, conv, latest)
			}
			s.describeMissing(bctx, uid, convID, atts)
		})
	}
	return res, nil
}

// encodedInputs 是代號化後送給模型的歷史、對話摘要與本次附件的代號（順序同附件）。
type encodedInputs struct {
	history     []historyEntry
	summary     string
	text        string // 本輪使用者文字（標記內的食品 UUID 已換成代號）
	refs        string // 本輪引用的「引用食品：」各行，沒有引用時為空
	attachments []string
}

// encodeInputs 把送給模型的記錄 ID 換成代號：系統提示的分類與帳戶（填入 dir.Codes，只查 ref_no、不寫入代號表）、
// 對話摘要與歷史（上線前保存的 UUID 即時換成代號，見 encodeHistory），以及本次訊息的附件（p 代號，記為已輸出）。
// 在自己的短交易中執行：配發代號時第一個鎖是對話列（refs），之後不再鎖其他列，
// 與 AppendMessage、DeleteConversation 等先鎖對話列的交易順序一致。
// 使用者本輪輸入的文字只換掉引用標記內的食品 UUID（見 encodeTurnText），其餘照原樣送出（下一輪起經歷史轉換）；
// 自訂指示跨對話共用，放入對話層級代號會破壞系統提示的共用快取。
func (s *Service) encodeInputs(ctx context.Context, uid uuid.UUID, reg *refs.Registry, dir *directory, summary, text string, history []chat.Message, hc historyContext, atts []chat.LoadedAttachment) (encodedInputs, error) {
	var in encodedInputs
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		if dir.Codes, err = refs.UserCodes(ctx, tx, dir.ids()); err != nil {
			return err
		}
		if in.summary, err = reg.EncodeText(ctx, tx, summary); err != nil {
			return err
		}
		if in.history, err = encodeHistory(ctx, tx, reg, history, hc); err != nil {
			return err
		}
		if in.text, in.refs, err = encodeTurnText(ctx, tx, reg, text); err != nil {
			return err
		}
		if len(atts) == 0 {
			return nil
		}
		ids := make([]string, len(atts))
		for i, a := range atts {
			ids[i] = a.ID.String()
		}
		v, err := reg.Encode(ctx, tx, ids)
		if err != nil {
			return err
		}
		in.attachments, err = codeList(v, len(ids))
		return err
	})
	return in, err
}

// codeList 把 Encode 字串清單的結果轉成代號清單；形狀、數量或元素型別不符時回錯誤。
func codeList(v any, n int) ([]string, error) {
	list, ok := v.([]any)
	if !ok || len(list) != n {
		return nil, fmt.Errorf("agent: 附件代號形狀不符 %T", v)
	}
	out := make([]string, len(list))
	for i, c := range list {
		code, ok := c.(string)
		if !ok {
			return nil, fmt.Errorf("agent: 附件代號型別不符 %T", c)
		}
		out[i] = code
	}
	return out, nil
}

// goBackground 啟動一個背景工作；關機已開始時不啟動，回傳 false。
func (s *Service) goBackground(convID uuid.UUID, fn func(context.Context)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		log.Printf("agent background conversation=%s code=skipped_shutdown", convID)
		return false
	}
	if s.bgCtx == nil {
		s.bgCtx, s.bgCancel = context.WithCancel(context.Background())
	}
	ctx := s.bgCtx
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		defer func() {
			if recover() != nil { // 只記錄代碼，不記錄 panic 內容
				log.Printf("agent background conversation=%s code=panic", convID)
			}
		}()
		fn(ctx)
	}()
	return true
}

// Wait 開始關機：之後的回覆不再啟動背景工作，並等待進行中的背景工作結束。
func (s *Service) Wait() { s.Shutdown(context.Background()) }

// Shutdown 同 Wait，但 ctx 結束時取消進行中的背景工作，等它們收尾後返回。
func (s *Service) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.closing = true
	cancel := s.bgCancel
	s.mu.Unlock()

	done := make(chan struct{})
	go func() { s.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		<-done
	}
}

// WaitIdle 等待目前的背景工作結束，但不停止接受新的背景工作。
// 只能在沒有回覆同時進行時呼叫（測試用）。
func (s *Service) WaitIdle() { s.bg.Wait() }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// run 以 ADK runner 執行一次回覆，回傳完整的回覆文字。
//
// 每次回覆建立新的記憶體 session，依序放入最近的歷史訊息（只帶文字），
// 再以 runner.Run 送出本次訊息。串流模式下 ADK 先送出 Partial 文字片段，
// 每次模型呼叫結束後再送出一個非 Partial 的完整回應；只有後者計入回覆文字，避免重複。
// 模型回應事件之外的用量（建立快取）由 context 的收集器取得，放在這一輪用量的最前面；失敗時同樣回傳。
func (s *Service) run(ctx context.Context, uid uuid.UUID, llm model.LLM, tb *tools.Toolbox, prompt string, history []historyEntry, msg *genai.Content, emit func(Delta)) (string, []chat.LLMCall, error) {
	ctx, rec := WithUsageRecorder(WithCallLabels(ctx, uid, "reply"))
	text, calls, err := s.runAgent(ctx, uid, llm, tb, prompt, history, msg, emit)
	return text, append(rec.Calls(), calls...), err
}

// runAgent 是 run 的本體，回傳回覆文字與模型回應事件的用量。
func (s *Service) runAgent(ctx context.Context, uid uuid.UUID, llm model.LLM, tb *tools.Toolbox, prompt string, history []historyEntry, msg *genai.Content, emit func(Delta)) (string, []chat.LLMCall, error) {
	var calls []chat.LLMCall // 每次模型呼叫的用量；失敗時也回傳已發生的呼叫
	tls, err := tb.ADKTools()
	if err != nil {
		return "", calls, err
	}
	ag, err := llmagent.New(llmagent.Config{
		Name:        agentName,
		Description: "Keel 記帳與財務分析助理",
		Model:       llm,
		// 使用 InstructionProvider：固定字串的 Instruction 會把 {…} 當成 session state 範本代換，
		// 使用者自訂指示或摘要中的大括號會出錯。
		InstructionProvider: func(agent.ReadonlyContext) (string, error) { return prompt, nil },
		Tools:               tls,
		// view_images 排入的圖片以一則使用者內容附在下一次模型呼叫的最後；只附一次，不進 session，下一則訊息不再帶。
		BeforeModelCallbacks: []llmagent.BeforeModelCallback{func(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
			if parts := tb.TakePendingImages(); len(parts) > 0 {
				req.Contents = append(req.Contents, &genai.Content{Role: genai.RoleUser, Parts: parts})
			}
			return nil, nil
		}},
	})
	if err != nil {
		return "", calls, err
	}

	sessions := session.InMemoryService()
	created, err := sessions.Create(ctx, &session.CreateRequest{AppName: appName, UserID: uid.String()})
	if err != nil {
		return "", calls, err
	}
	sess := created.Session
	for _, m := range history {
		ev := session.NewEvent(ctx, "history")
		if m.Role == "assistant" {
			ev.Author = agentName
			ev.Content = genai.NewContentFromText(m.Text, genai.RoleModel)
		} else {
			ev.Author = "user"
			ev.Content = genai.NewContentFromText(m.Text, genai.RoleUser)
		}
		if err := sessions.AppendEvent(ctx, sess, ev); err != nil {
			return "", calls, err
		}
	}

	r, err := runner.New(runner.Config{AppName: appName, Agent: ag, SessionService: sessions})
	if err != nil {
		return "", calls, err
	}
	cfg := agent.RunConfig{StreamingMode: agent.StreamingModeSSE, MaxLLMCalls: maxLLMCalls}

	var final strings.Builder
	streamed := false // 目前這次模型呼叫是否已送出 Partial 片段
	done := false     // 已收到本 agent 的最終回應（沒有待執行的工具呼叫）
	for ev, err := range r.Run(ctx, uid.String(), sess.ID(), msg, cfg) {
		if err != nil {
			// 模型已給出最終回應後用戶端才斷線：ADK 收尾時會回 context 錯誤，回覆本身已完整，照常保存。
			if done && ctx.Err() != nil {
				break
			}
			return "", calls, err
		}
		if ev == nil || ev.Author != agentName {
			continue
		}
		// 每次模型呼叫只有最後的非 Partial 回應算一次用量；模型中止的回應也照算。
		if !ev.Partial && ev.UsageMetadata != nil {
			calls = append(calls, llmCall("reply", llm.Name(), ev.UsageMetadata))
		}
		if !ev.Partial && ev.ErrorCode != "" {
			return "", calls, fmt.Errorf("agent: 模型回應中止 (%s)", ev.ErrorCode)
		}
		// 不同次模型呼叫（例如工具呼叫前後）的文字以空行分隔；串流在新一輪的第一段文字前送出一次分隔。
		t := modelText(ev.Content)
		if ev.Partial {
			if t != "" {
				if !streamed && final.Len() > 0 {
					emit(Delta{Text: turnSeparator})
				}
				emit(Delta{Text: t})
				streamed = true
			}
			continue
		}
		if t != "" {
			if !streamed {
				if final.Len() > 0 {
					emit(Delta{Text: turnSeparator})
				}
				emit(Delta{Text: t})
			}
			if final.Len() > 0 {
				final.WriteString(turnSeparator)
			}
			final.WriteString(t)
		}
		streamed = false
		done = ev.IsFinalResponse()
	}
	return final.String(), calls, nil
}

// modelText 取出模型回應中給使用者看的文字（不含思考內容）。
func modelText(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var sb strings.Builder
	for _, p := range c.Parts {
		if p != nil && !p.Thought {
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

// userContent 是本次送給模型的使用者內容：文字（已代號化），接著是引用食品各行 refs（見 foodRefLines，可為空），
// 附件時再加上「附件：」一行列出附件代號 codes（順序同 atts），最後是每個附件的 inline 圖片。
func userContent(text, refs string, atts []chat.LoadedAttachment, codes []string) *genai.Content {
	c := &genai.Content{Role: genai.RoleUser}
	if refs != "" {
		if text != "" {
			text += "\n"
		}
		text += refs
	}
	if len(codes) > 0 {
		line := "附件：" + strings.Join(codes, ", ")
		if text != "" {
			text += "\n" + line
		} else {
			text = line
		}
	}
	if text != "" {
		c.Parts = append(c.Parts, genai.NewPartFromText(text))
	}
	for _, a := range atts {
		c.Parts = append(c.Parts, genai.NewPartFromBytes(a.Data, a.ContentType))
	}
	return c
}

// firstUserText 回傳對話中第一則有文字的使用者訊息（在帶入的歷史範圍內），沒有則為本次訊息。
func firstUserText(history []chat.Message, current string) string {
	for _, m := range history {
		if m.Role == "user" && m.Content != "" {
			return m.Content
		}
	}
	return current
}

// llmCall 把模型回應的用量轉成一筆用量紀錄。
func llmCall(kind, model string, u *genai.GenerateContentResponseUsageMetadata) chat.LLMCall {
	return chat.LLMCall{
		Kind:             kind,
		Model:            model,
		PromptTokens:     u.PromptTokenCount,
		CachedTokens:     u.CachedContentTokenCount,
		OutputTokens:     u.CandidatesTokenCount,
		ThinkingTokens:   u.ThoughtsTokenCount,
		ToolPromptTokens: u.ToolUsePromptTokenCount,
	}
}

// storeReplyUsage 在自己的交易中寫入這一輪回覆的用量，連到使用者訊息；有保存 AI 回覆時也連到它，
// 並把用量摘要放進 res.AssistantMessage.Usage。用量寫入失敗只記錄錯誤代碼，不影響回覆。
func (s *Service) storeReplyUsage(ctx context.Context, uid, convID uuid.UUID, res *ReplyResult, calls []chat.LLMCall) {
	if len(calls) == 0 {
		return
	}
	var asst *uuid.UUID
	if res.AssistantMessage.ID != uuid.Nil {
		asst = &res.AssistantMessage.ID
	}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return chat.InsertUsage(ctx, tx, uid, convID, &res.UserMessage.ID, asst, calls)
	})
	if err != nil {
		log.Printf("agent reply conversation=%s store_usage code=%s", convID, errCode(err))
		return
	}
	if asst != nil {
		res.AssistantMessage.Usage = chat.SummarizeUsage(calls)
	}
}

// storeSideUsage 寫入標題或摘要呼叫的用量（不連到訊息）；失敗只記錄錯誤代碼。
func (s *Service) storeSideUsage(ctx context.Context, uid, convID uuid.UUID, kind string, call *chat.LLMCall) {
	if call == nil {
		return
	}
	c := *call
	c.Kind = kind
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return chat.InsertUsage(ctx, tx, uid, convID, nil, nil, []chat.LLMCall{c})
	})
	if err != nil {
		log.Printf("agent %s conversation=%s store_usage code=%s", kind, convID, errCode(err))
	}
}

// generate 以預設模型呼叫一次（不帶工具、不串流），回傳文字與用量（沒有用量時為 nil，失敗時也回傳）。
func (s *Service) generate(ctx context.Context, system string, contents []*genai.Content) (string, *chat.LLMCall, error) {
	var call *chat.LLMCall // 最後一個帶用量的回應
	llm, ok := s.Models.Get(s.Models.Default())
	if !ok {
		return "", nil, ErrModelNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, sideCallTime)
	defer cancel()
	req := &model.LLMRequest{
		Contents: contents,
		Config:   &genai.GenerateContentConfig{SystemInstruction: genai.NewContentFromText(system, genai.RoleUser)},
	}
	var sb strings.Builder
	for resp, err := range llm.GenerateContent(ctx, req, false) {
		if err != nil {
			return "", call, err
		}
		if resp == nil {
			continue
		}
		if !resp.Partial && resp.UsageMetadata != nil {
			c := llmCall("", llm.Name(), resp.UsageMetadata)
			call = &c
		}
		if resp.ErrorCode != "" {
			return "", call, fmt.Errorf("agent: 模型回應中止 (%s)", resp.ErrorCode)
		}
		if !resp.Partial {
			sb.WriteString(modelText(resp.Content))
		}
	}
	return sb.String(), call, nil
}

// generateTitle 以模型產生 20 字以內的標題；失敗或空白時取使用者第一則訊息的前 20 字。
func (s *Service) generateTitle(ctx context.Context, uid, convID uuid.UUID, first string) {
	title := ""
	if first != "" {
		out, call, err := s.generate(WithCallLabels(ctx, uid, "title"), titlePrompt, []*genai.Content{genai.NewContentFromText(first, genai.RoleUser)})
		s.storeSideUsage(ctx, uid, convID, "title", call)
		if err != nil {
			log.Printf("agent title conversation=%s code=%s", convID, errCode(err))
		} else {
			title = cleanTitle(out)
		}
		if title == "" {
			title = truncate(strings.Join(strings.Fields(first), " "), titleRunes)
		}
	}
	if title == "" {
		return
	}
	if _, err := s.Chat.SetTitleIfEmpty(ctx, uid, convID, title); err != nil {
		log.Printf("agent title conversation=%s code=%s", convID, errCode(err))
	}
}

// cleanTitle 取模型輸出的第一行，去掉引號與前後空白，限制長度。
func cleanTitle(out string) string {
	line := strings.TrimSpace(out)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	line = strings.Trim(line, " \t\"'「」『』“”《》。")
	return truncate(strings.TrimSpace(line), titleRunes)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// summarize 把先前摘要與 seq 在 (conv.SummaryUpto, latest-historySize] 的訊息（已移出上下文範圍、尚未濃縮）
// 濃縮成新摘要，並與涵蓋範圍 latest-historySize 一起保存。超過 summaryBatch 則時只帶最新的 summaryBatch 則。
func (s *Service) summarize(ctx context.Context, uid uuid.UUID, conv chat.Conversation, latest int64) {
	upto := latest - historySize
	msgs, err := s.Chat.ListMessages(ctx, uid, conv.ID, upto+1, summaryBatch)
	if err != nil {
		log.Printf("agent summary conversation=%s code=%s", conv.ID, errCode(err))
		return
	}
	var older []chat.Message // 由舊到新（ListMessages 由新到舊）
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m.Seq > conv.SummaryUpto {
			older = append(older, m)
		}
	}
	// 摘要的輸入（先前摘要與較早的訊息）同樣換成代號；配發代號時第一個鎖是對話列（見 encodeInputs）。
	var entries []historyEntry
	var prev string
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		hc, err := loadHistoryContext(ctx, tx, older)
		if err != nil {
			return err
		}
		reg := refs.New(conv.ID, uid)
		if prev, err = reg.EncodeText(ctx, tx, conv.Summary); err != nil {
			return err
		}
		entries, err = encodeHistory(ctx, tx, reg, older, hc)
		return err
	})
	if err != nil {
		log.Printf("agent summary conversation=%s code=%s", conv.ID, errCode(err))
		return
	}
	var sb strings.Builder
	sb.WriteString("先前摘要：\n")
	if prev != "" {
		sb.WriteString(prev)
	} else {
		sb.WriteString("（無）")
	}
	sb.WriteString("\n\n較早的訊息：")
	for _, m := range entries {
		who := "使用者"
		if m.Role == "assistant" {
			who = "助理"
		}
		sb.WriteString("\n" + who + "：" + m.Text)
	}
	out, call, err := s.generate(WithCallLabels(ctx, uid, "summary"), summaryPrompt, []*genai.Content{genai.NewContentFromText(sb.String(), genai.RoleUser)})
	s.storeSideUsage(ctx, uid, conv.ID, "summary", call)
	if err == nil && strings.TrimSpace(out) == "" {
		err = errors.New("empty summary")
	}
	if err != nil {
		log.Printf("agent summary conversation=%s code=%s", conv.ID, errCode(err))
		return
	}
	if err := s.Chat.SetSummary(ctx, uid, conv.ID, truncate(strings.TrimSpace(out), summaryRunes), upto); err != nil {
		log.Printf("agent summary conversation=%s code=%s", conv.ID, errCode(err))
	}
}

// errCode 把錯誤轉成可記錄的代碼，不含訊息內容：apperr 代碼、SQLSTATE 或錯誤型別。
func errCode(err error) string {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return "sqlstate_" + pg.Code
	}
	var api genai.APIError
	if errors.As(err, &api) {
		return fmt.Sprintf("model_http_%d", api.Code)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, agent.ErrLLMCallsLimitExceeded):
		return "llm_calls_limit"
	}
	return fmt.Sprintf("%T", err)
}

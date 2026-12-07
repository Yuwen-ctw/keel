// Package tools 提供 AI agent 可呼叫的工具。工具一律綁定登入者，
// 使用者身分只來自 Toolbox.UserID，絕不取自模型輸出；模型給的任何 ID 都在該使用者的 RLS 交易內查詢。
package tools

import (
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/genai"

	"keel/internal/agent/refs"
	"keel/internal/analytics/networth"
	"keel/internal/analytics/nutrition"
	"keel/internal/analytics/pivot"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/finance/investments"
	"keel/internal/finance/reports"
	"keel/internal/platform/apperr"
)

// Toolbox 是一次回覆可用的工具集合。
type Toolbox struct {
	UserID    uuid.UUID // 只由 agent 依登入身分設定
	MessageID uuid.UUID // 觸發這次回覆的使用者訊息，作為草稿來源
	Pool      *pgxpool.Pool

	// ConversationID 是目前對話：用於工具呼叫日誌，以及限定 replace_draft／discard_draft 只能操作本對話中 AI 建立的草稿。
	// 零值時這兩個工具一律拒絕。
	ConversationID uuid.UUID

	// Refs 是本對話的記錄代號登錄：ADK 包裝層以它把模型給的代號換回 UUID、把輸出中的 UUID 換成代號。
	// Toolbox 方法本身只收 UUID，直接呼叫方法時不經過代號；nil 時 ADKTools 回錯誤。
	Refs *refs.Registry

	Categories  *categories.Service
	Accounts    *accounts.Service
	Investments *investments.Service
	BudgetRules *budgetrules.Service
	Events      *events.Service
	Reports     *reports.Service
	PivotSvc    *pivot.Service
	NetWorthSvc *networth.Service
	Attachments *chat.AttachmentService // 需要 blob 儲存，由呼叫端設定；查詢工具不使用

	// CurrentAttachments 是觸發這次回覆的使用者訊息的附件；note_images 只能記錄這些圖片。
	CurrentAttachments []uuid.UUID

	Foods     *diet.FoodService
	Meals     *diet.MealService
	Targets   *diet.TargetService
	Nutrition *nutrition.Service
	Lookup    NutritionLookup // 上網查營養；需要模型，由呼叫端設定，nil 時 lookup_food_nutrition 回錯誤

	// Now 是現在時間（飲食紀錄沒給 eaten_at 時使用）；nil 時用 time.Now。
	Now func() time.Time

	Shown    []uuid.UUID // 這次回覆要顯示成卡片的事件（建立或修改的草稿；存在 assistant 訊息的 event_ids）
	Affected []uuid.UUID // 這次回覆影響的所有事件（含捨棄的草稿；只通知前端重新讀取），包含 Shown
	mu       sync.Mutex  // 保護 Shown、Affected、sideCalls、errRepeats、pendingImages 與 queries：同一步的多個工具呼叫會平行執行

	sideCalls     []chat.LLMCall // 工具額外發出的模型呼叫（營養查詢），由 agent 連到這次回覆
	errRepeats    map[string]int // 工具名稱加錯誤訊息 -> 本次回覆已出現次數
	pendingImages []*genai.Part  // view_images 排入、下一次模型呼叫要附上的圖片
	queries       []queryRecord  // 本次回覆成功的查詢工具呼叫（參數與結果的 JSON），由 recordQuery 依序加入
}

// New 以連線池建立各 Service；events 需帶有業務模組，由呼叫端傳入。
func New(pool *pgxpool.Pool, ev *events.Service, uid, messageID uuid.UUID) *Toolbox {
	return &Toolbox{
		UserID:      uid,
		MessageID:   messageID,
		Pool:        pool,
		Categories:  &categories.Service{Pool: pool},
		Accounts:    &accounts.Service{Pool: pool},
		Investments: &investments.Service{Pool: pool},
		BudgetRules: &budgetrules.Service{Pool: pool},
		Events:      ev,
		Reports:     &reports.Service{Pool: pool},
		PivotSvc:    &pivot.Service{Pool: pool},
		NetWorthSvc: &networth.Service{Pool: pool, Valuer: &reports.Service{Pool: pool}},
		Foods:       &diet.FoodService{Pool: pool},
		Meals:       &diet.MealService{Pool: pool},
		Targets:     &diet.TargetService{Pool: pool},
		Nutrition:   &nutrition.Service{Pool: pool},
	}
}

// appErr 確保工具只回 *apperr.Error：其他錯誤（資料庫等）一律轉成 internal，不帶細節給模型。
func appErr(err error) error {
	if err == nil {
		return nil
	}
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae
	}
	return &apperr.Error{Code: "internal", Message: "系統錯誤，請稍後再試", Cause: err}
}

// parseID 解析模型給的 ID。
func parseID(field, v string) (uuid.UUID, error) {
	id, err := uuid.Parse(v)
	if err != nil {
		return uuid.Nil, apperr.Invalid(field, "ID 格式不正確")
	}
	return id, nil
}

func parseIDs(field string, vs []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(vs))
	for _, v := range vs {
		id, err := parseID(field, v)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// SideCalls 回傳這次回覆中工具額外發出的模型呼叫（目前只有營養查詢）的複本。
func (tb *Toolbox) SideCalls() []chat.LLMCall {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	return append([]chat.LLMCall(nil), tb.sideCalls...)
}

package agent

import (
	"context"
	"log"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"keel/internal/chat"
	"keel/internal/platform/db"
)

const imageNoteRunes = 1000

// describeMissing 為這則訊息中仍沒有描述的圖片各呼叫一次模型補上描述。
// 失敗、逾時或超過用量上限都只記錄錯誤代碼，不重試，描述留空。
func (s *Service) describeMissing(ctx context.Context, uid, convID uuid.UUID, atts []chat.LoadedAttachment) {
	if len(atts) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(atts))
	for i, a := range atts {
		ids[i] = a.ID
	}
	var have map[uuid.UUID]string
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		var err error
		have, err = chat.AttachmentDescriptions(ctx, tx, ids)
		return err
	})
	if err != nil {
		log.Printf("agent image_note conversation=%s code=%s", convID, errCode(err))
		return
	}
	for _, a := range atts {
		if _, ok := have[a.ID]; ok {
			continue
		}
		if err := s.checkDailyLimit(ctx, uid); err != nil {
			log.Printf("agent image_note conversation=%s code=%s", convID, errCode(err))
			return
		}
		content := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromBytes(a.Data, a.ContentType)}}
		out, call, err := s.generate(WithCallLabels(ctx, uid, "image_note"), imageNotePrompt, []*genai.Content{content})
		s.storeSideUsage(ctx, uid, convID, "image_note", call)
		if err != nil {
			log.Printf("agent image_note conversation=%s code=%s", convID, errCode(err))
			continue
		}
		desc := strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(out, "\x00", ""), ""))
		desc = strings.TrimSpace(truncate(desc, imageNoteRunes))
		if desc == "" {
			continue
		}
		err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
			_, err := chat.SetAttachmentDescription(ctx, tx, a.ID, desc)
			return err
		})
		if err != nil {
			log.Printf("agent image_note conversation=%s code=%s", convID, errCode(err))
		}
	}
}

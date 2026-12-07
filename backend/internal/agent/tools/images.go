package tools

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genai"

	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// maxImageNoteRunes 是單張圖片描述的字數上限。
const maxImageNoteRunes = 1000

// ImageNote 是一張圖片的描述。
type ImageNote struct {
	AttachmentID string `json:"attachment_id" ref:"p" jsonschema:"圖片的附件代號，例如 p2"`
	Description  string `json:"description" jsonschema:"客觀列出品項、估計份量、看得到的文字與價格；看不到價格時寫明「沒有看得到的價格」，最多 1000 字"`
}

// NoteImagesArgs 是 note_images 的參數。
type NoteImagesArgs struct {
	Notes []ImageNote `json:"notes"`
}

// NoteImagesResult 是 note_images 的結果。
type NoteImagesResult struct {
	Saved int `json:"saved"`
}

// NoteImages 記錄這則訊息圖片的描述；每張圖片只能記錄一次，全部成功才保存。
func (tb *Toolbox) NoteImages(ctx context.Context, args NoteImagesArgs) (NoteImagesResult, error) {
	if len(args.Notes) == 0 {
		return NoteImagesResult{}, apperr.Invalid("notes", "至少要記錄一張圖片")
	}
	ids := make([]uuid.UUID, len(args.Notes))
	for i, n := range args.Notes {
		field := "notes[" + strconv.Itoa(i) + "]"
		id, err := uuid.Parse(n.AttachmentID)
		if err != nil || !slices.Contains(tb.CurrentAttachments, id) {
			return NoteImagesResult{}, apperr.Invalid(field+".attachment_id", "只能記錄這則訊息的圖片")
		}
		d := strings.TrimSpace(n.Description)
		if d == "" {
			return NoteImagesResult{}, apperr.Invalid(field+".description", "描述不可空白")
		}
		if !utf8.ValidString(d) || strings.ContainsRune(d, 0) {
			return NoteImagesResult{}, apperr.Invalid(field+".description", "描述含有無效字元")
		}
		if slices.Contains(ids[:i], id) {
			return NoteImagesResult{}, apperr.Invalid(field+".attachment_id", "同一張圖片不可重複記錄")
		}
		if utf8.RuneCountInString(d) > maxImageNoteRunes {
			return NoteImagesResult{}, apperr.Invalid(field+".description", "描述不得超過 1000 字")
		}
		args.Notes[i].Description = d
		ids[i] = id
	}
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) error {
		for i, n := range args.Notes {
			ok, err := chat.SetAttachmentDescription(ctx, tx, ids[i], n.Description)
			if err != nil {
				return err
			}
			if !ok {
				return apperr.Invalid("notes["+strconv.Itoa(i)+"].attachment_id", "這張圖片已有描述")
			}
		}
		return nil
	})
	if err != nil {
		return NoteImagesResult{}, err
	}
	return NoteImagesResult{Saved: len(args.Notes)}, nil
}

// maxViewImages 是 view_images 一次可重看的圖片數上限。
const maxViewImages = 4

// ViewImagesArgs 是 view_images 的參數。
type ViewImagesArgs struct {
	AttachmentIDs []string `json:"attachment_ids" ref:"p" jsonschema:"要重看的圖片附件代號（例如 p2），1～4 個"`
}

// ViewImagesResult 是 view_images 的結果。
type ViewImagesResult struct {
	Attached int `json:"attached"`
}

// ViewImages 讀取本對話訊息中的圖片，排入下一次模型呼叫（由 TakePendingImages 取出）。
func (tb *Toolbox) ViewImages(ctx context.Context, args ViewImagesArgs) (ViewImagesResult, error) {
	if n := len(args.AttachmentIDs); n == 0 || n > maxViewImages {
		return ViewImagesResult{}, apperr.Invalid("attachment_ids", "圖片需為 1～4 個")
	}
	notHere := apperr.Invalid("attachment_ids", "只能重看本對話中的圖片")
	ids := make([]uuid.UUID, len(args.AttachmentIDs))
	for i, s := range args.AttachmentIDs {
		id, err := uuid.Parse(s)
		if err != nil {
			return ViewImagesResult{}, notHere
		}
		if slices.Contains(ids[:i], id) {
			return ViewImagesResult{}, apperr.Invalid("attachment_ids", "同一張圖片不可重複")
		}
		if slices.Contains(tb.CurrentAttachments, id) {
			return ViewImagesResult{}, apperr.Invalid("attachment_ids", "這則訊息的圖片已附上，不必重看")
		}
		ids[i] = id
	}
	if tb.Attachments == nil || tb.ConversationID == uuid.Nil {
		return ViewImagesResult{}, notHere
	}
	var ok bool
	err := db.WithUserTx(ctx, tb.Pool, tb.UserID, func(tx pgx.Tx) (err error) {
		ok, err = chat.AttachmentsInConversation(ctx, tx, tb.ConversationID, ids)
		return err
	})
	if err != nil {
		return ViewImagesResult{}, err
	}
	if !ok {
		return ViewImagesResult{}, notHere
	}
	parts, err := tb.Attachments.ModelParts(ctx, tb.UserID, ids)
	if err != nil {
		return ViewImagesResult{}, err
	}
	tb.mu.Lock()
	tb.pendingImages = append(tb.pendingImages, parts...)
	tb.mu.Unlock()
	return ViewImagesResult{Attached: len(parts)}, nil
}

// TakePendingImages 取出並清空待附加的圖片 part（BeforeModelCallback 使用）。
func (tb *Toolbox) TakePendingImages() []*genai.Part {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	parts := tb.pendingImages
	tb.pendingImages = nil
	return parts
}

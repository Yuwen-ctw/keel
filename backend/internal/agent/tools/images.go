package tools

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
)

// maxImageNoteRunes 是單張圖片描述的字數上限。
const maxImageNoteRunes = 1000

// ImageNote 是一張圖片的描述。
type ImageNote struct {
	AttachmentID string `json:"attachment_id"`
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

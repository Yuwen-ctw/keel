package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/genai"

	"keel/internal/blob"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/httpx"
)

// MaxAttachmentBytes 是單一附件大小上限。
const MaxAttachmentBytes = 10 << 20

// MaxTotalAttachmentBytes 是同一則訊息所有附件的總大小上限（送給模型的 inline 資料有大小限制）。
const MaxTotalAttachmentBytes = 15 << 20

var allowedTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

type Attachment struct {
	ID          uuid.UUID `json:"id"`
	ContentType string    `json:"content_type"`
	SizeBytes   int       `json:"size_bytes"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"created_at"`
}

type LoadedAttachment struct {
	Attachment
	Data []byte `json:"-"`
}

type AttachmentService struct {
	Pool *pgxpool.Pool
	Blob blob.Store
}

// Upload 以內容判斷類型（忽略用戶端宣告），先寫入 blob 再新增中繼資料列；
// 若新增列失敗，立即刪除剛寫入的 blob（刪除失敗時由每日清理處理）。
func (s *AttachmentService) Upload(ctx context.Context, uid uuid.UUID, r io.Reader) (Attachment, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxAttachmentBytes+1))
	if err != nil {
		return Attachment{}, err
	}
	if len(data) > MaxAttachmentBytes {
		return Attachment{}, apperr.Invalid("file", "檔案不得超過 10 MiB")
	}
	if len(data) == 0 {
		return Attachment{}, apperr.Invalid("file", "檔案不得為空")
	}
	ct := http.DetectContentType(data)
	if !allowedTypes[ct] {
		return Attachment{}, apperr.Invalid("file", "只接受 JPEG、PNG 或 WebP 圖片")
	}
	sum := sha256.Sum256(data)
	a := Attachment{ID: uuid.New(), ContentType: ct, SizeBytes: len(data), SHA256: hex.EncodeToString(sum[:])}
	key := blob.NewKey(uid)
	if err := s.Blob.Put(ctx, key, ct, bytes.NewReader(data)); err != nil {
		return Attachment{}, err
	}
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO chat.attachments (id, user_id, content_type, size_bytes, sha256, storage_key)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING created_at`,
			a.ID, uid, a.ContentType, a.SizeBytes, a.SHA256, key).Scan(&a.CreatedAt)
	})
	if err != nil {
		s.deleteBlob(ctx, key) // 沒有資料列的檔案即是孤兒，立即刪除；失敗由每日對帳清除
		return Attachment{}, err
	}
	return a, nil
}

// blobDeleteTimeout 是補償刪除檔案的時間上限；請求可能已取消，因此另起 context。
const blobDeleteTimeout = 10 * time.Second

// deleteBlob 盡力刪除檔案，失敗只記錄（不含 key 與內容），由每日對帳清除。
func (s *AttachmentService) deleteBlob(ctx context.Context, key string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), blobDeleteTimeout)
	defer cancel()
	if err := s.Blob.Delete(dctx, key); err != nil {
		log.Printf("attachment: 刪除檔案失敗，留待每日對帳清除")
	}
}

// Delete 刪除使用者自己、尚未被任何訊息引用的附件：先刪資料列再刪檔案。
// 已被引用時回 conflict（資料庫 trigger 保證）；不存在或不屬於此使用者回 not_found。
func (s *AttachmentService) Delete(ctx context.Context, uid, id uuid.UUID) error {
	var key string
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `DELETE FROM chat.attachments WHERE id = $1 RETURNING storage_key`, id).Scan(&key)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound("找不到附件")
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" && pe.Message == referencedGuardMessage {
		return apperr.Conflict("附件已用於訊息，不能刪除")
	}
	if err != nil {
		return err
	}
	s.deleteBlob(ctx, key)
	return nil
}

// referencedGuardMessage 是 trigger chat.attachments_referenced_guard 拒絕刪除時的訊息。
const referencedGuardMessage = "attachment is referenced by a message"

func (s *AttachmentService) meta(ctx context.Context, uid uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Attachment, map[uuid.UUID]string, error) {
	atts := map[uuid.UUID]Attachment{}
	keys := map[uuid.UUID]string{}
	err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, content_type, size_bytes, sha256, created_at, storage_key
			FROM chat.attachments WHERE id = ANY($1)`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Attachment
			var k string
			if err := rows.Scan(&a.ID, &a.ContentType, &a.SizeBytes, &a.SHA256, &a.CreatedAt, &k); err != nil {
				return err
			}
			atts[a.ID], keys[a.ID] = a, k
		}
		return rows.Err()
	})
	return atts, keys, err
}

func (s *AttachmentService) Open(ctx context.Context, uid, id uuid.UUID) (Attachment, io.ReadCloser, error) {
	atts, keys, err := s.meta(ctx, uid, []uuid.UUID{id})
	if err != nil {
		return Attachment{}, nil, err
	}
	a, ok := atts[id]
	if !ok {
		return Attachment{}, nil, apperr.NotFound("找不到附件")
	}
	rc, err := s.Blob.Get(ctx, keys[id])
	if errors.Is(err, blob.ErrNotFound) {
		return Attachment{}, nil, apperr.NotFound("找不到附件")
	}
	if err != nil {
		return Attachment{}, nil, err
	}
	return a, rc, nil
}

// Load 依傳入順序讀出附件內容；任一不屬於此使用者即回 not_found。
// 讀取內容前先以中繼資料檢查總大小，超過 MaxTotalAttachmentBytes 回 invalid。
func (s *AttachmentService) Load(ctx context.Context, uid uuid.UUID, ids []uuid.UUID) ([]LoadedAttachment, error) {
	atts, keys, err := s.meta(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, id := range ids {
		a, ok := atts[id]
		if !ok {
			return nil, apperr.NotFound("找不到附件")
		}
		total += a.SizeBytes
	}
	if total > MaxTotalAttachmentBytes {
		return nil, apperr.Invalid("attachment_ids", "附件總大小不得超過 15 MB")
	}
	out := make([]LoadedAttachment, 0, len(ids))
	for _, id := range ids {
		a, ok := atts[id]
		if !ok {
			return nil, apperr.NotFound("找不到附件")
		}
		rc, err := s.Blob.Get(ctx, keys[id])
		if errors.Is(err, blob.ErrNotFound) {
			return nil, apperr.NotFound("找不到附件")
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, LoadedAttachment{Attachment: a, Data: data})
	}
	return out, nil
}

// AttachmentHandler 提供附件上傳與下載端點。
type AttachmentHandler struct{ Svc *AttachmentService }

func (h *AttachmentHandler) Upload(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxAttachmentBytes+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.WriteError(w, apperr.Invalid("file", "請以 multipart/form-data 上傳"))
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			httpx.WriteError(w, apperr.Invalid("file", "缺少 file 欄位或檔案過大"))
			return
		}
		if part.FormName() != "file" {
			continue
		}
		a, err := h.Svc.Upload(r.Context(), u, part)
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				err = apperr.Invalid("file", "檔案不得超過 10 MiB")
			}
			httpx.WriteError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, a)
		return
	}
}

func (h *AttachmentHandler) Get(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	a, rc, err := h.Svc.Open(r.Context(), u, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", a.ContentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	io.Copy(w, rc)
}

func (h *AttachmentHandler) Delete(w http.ResponseWriter, r *http.Request) {
	u, err := uidOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := idOf(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.Svc.Delete(r.Context(), u, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AttachmentHandler) Register(authed func(pattern string, handler http.Handler)) {
	authed("POST /v1/attachments", http.HandlerFunc(h.Upload))
	authed("GET /v1/attachments/{id}", http.HandlerFunc(h.Get))
	authed("DELETE /v1/attachments/{id}", http.HandlerFunc(h.Delete))
}

// SetAttachmentDescription 只在附件尚無描述時寫入；已有描述或附件不屬於此使用者時回 false。
func SetAttachmentDescription(ctx context.Context, tx pgx.Tx, id uuid.UUID, desc string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE chat.attachments SET description = $2 WHERE id = $1 AND description IS NULL`, id, desc)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// AttachmentDescriptions 回傳已有描述的附件（id → 描述）；沒有描述或不屬於此使用者的不在結果中。
func AttachmentDescriptions(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, description FROM chat.attachments WHERE id = ANY($1) AND description IS NOT NULL`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var d string
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, rows.Err()
}

// AttachmentsInConversation 回報 ids 是否全部被該對話的訊息引用（在使用者的 RLS 交易內，看不到別人的訊息）。
func AttachmentsInConversation(ctx context.Context, tx pgx.Tx, convID uuid.UUID, ids []uuid.UUID) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	var missing bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM unnest($2::uuid[]) AS want(id)
			WHERE NOT EXISTS (SELECT 1 FROM chat.messages m WHERE m.conversation_id = $1 AND want.id = ANY (m.attachment_ids)))`,
		convID, ids).Scan(&missing)
	if err != nil {
		return false, err
	}
	return !missing, nil
}

// ModelParts 依序回傳附件給模型的 part：儲存區實作 URIer 時為 genai.NewPartFromURI，否則讀出內容為 genai.NewPartFromBytes。
// 任一不屬於此使用者即回 not_found。
func (s *AttachmentService) ModelParts(ctx context.Context, uid uuid.UUID, ids []uuid.UUID) ([]*genai.Part, error) {
	u, ok := s.Blob.(blob.URIer)
	if !ok {
		loaded, err := s.Load(ctx, uid, ids)
		if err != nil {
			return nil, err
		}
		out := make([]*genai.Part, len(loaded))
		for i, a := range loaded {
			out[i] = genai.NewPartFromBytes(a.Data, a.ContentType)
		}
		return out, nil
	}
	atts, keys, err := s.meta(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*genai.Part, 0, len(ids))
	for _, id := range ids {
		a, ok := atts[id]
		if !ok {
			return nil, apperr.NotFound("找不到附件")
		}
		out = append(out, genai.NewPartFromURI(u.URI(keys[id]), a.ContentType))
	}
	return out, nil
}

package chat_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/auth/authtest"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

var pngBytes = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0x0D, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1F, 0x15, 0xC4, 0x89}

func attSetup(t *testing.T) (*chat.AttachmentService, uuid.UUID, uuid.UUID) {
	t.Helper()
	pool := testdb.New(t)
	return &chat.AttachmentService{Pool: pool, Blob: blob.Local{Dir: t.TempDir()}}, testdb.NewUser(t, pool), testdb.NewUser(t, pool)
}

func TestUpload_StoresAndReadsBack(t *testing.T) {
	s, uid, _ := attSetup(t)
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	sum := sha256.Sum256(pngBytes)
	testdb.Require(t, a.ContentType == "image/png" && a.SHA256 == hex.EncodeToString(sum[:]) && a.SizeBytes == len(pngBytes), "got %+v", a)
	got, rc, err := s.Open(ctx, uid, a.ID)
	testdb.Require(t, err == nil, "open: %v", err)
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	testdb.Require(t, bytes.Equal(b, pngBytes) && got.ID == a.ID, "bytes mismatch")
	loaded, err := s.Load(ctx, uid, []uuid.UUID{a.ID})
	testdb.Require(t, err == nil && len(loaded) == 1 && bytes.Equal(loaded[0].Data, pngBytes), "load: %v", err)
}

func TestUpload_RejectsNonImageAndTooLarge(t *testing.T) {
	s, uid, _ := attSetup(t)
	ctx := context.Background()
	_, err := s.Upload(ctx, uid, bytes.NewReader([]byte("just some text")))
	wantApp(t, err, "invalid", "file")
	big := append(append([]byte{}, pngBytes...), make([]byte, 10<<20+1-len(pngBytes))...)
	_, err = s.Upload(ctx, uid, bytes.NewReader(big))
	wantApp(t, err, "invalid", "file")
	ok := append(append([]byte{}, pngBytes...), make([]byte, 10<<20-len(pngBytes))...)
	_, err = s.Upload(ctx, uid, bytes.NewReader(ok))
	testdb.Require(t, err == nil, "exactly 10MiB should pass: %v", err)
}

func TestUpload_SniffsContentType(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{}, server.WithBlob(blob.Local{Dir: t.TempDir()}))
	post := func(declared string, data []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		hd := textproto.MIMEHeader{}
		hd.Set("Content-Disposition", `form-data; name="file"; filename="a.png"`)
		hd.Set("Content-Type", declared)
		p, _ := mw.CreatePart(hd)
		p.Write(data)
		mw.Close()
		req := httptest.NewRequest("POST", "/v1/attachments", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post("image/png", []byte("%PDF-1.4\n%fake pdf content"))
	testdb.Require(t, rec.Code == http.StatusBadRequest, "pdf as png: %d %s", rec.Code, rec.Body)
	rec = post("text/plain", pngBytes)
	testdb.Require(t, rec.Code == http.StatusCreated, "png: %d %s", rec.Code, rec.Body)
}

func TestAttachments_OtherUserNotFound(t *testing.T) {
	s, a, b := attSetup(t)
	ctx := context.Background()
	att, err := s.Upload(ctx, a, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	_, _, err = s.Open(ctx, b, att.ID)
	wantApp(t, err, "not_found", "")
	_, err = s.Load(ctx, b, []uuid.UUID{att.ID})
	wantApp(t, err, "not_found", "")
}

func TestSetAttachmentDescription_OnlyOnce(t *testing.T) {
	s, uid, _ := attSetup(t)
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	set := func(desc string) bool {
		var ok bool
		err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
			ok, err = chat.SetAttachmentDescription(ctx, tx, a.ID, desc)
			return err
		})
		testdb.Require(t, err == nil, "set: %v", err)
		return ok
	}
	testdb.Require(t, set("第一次"), "第一次應寫入")
	testdb.Require(t, !set("第二次"), "已有描述不可覆寫")
	var got map[uuid.UUID]string
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
		got, err = chat.AttachmentDescriptions(ctx, tx, []uuid.UUID{a.ID})
		return err
	})
	testdb.Require(t, err == nil && got[a.ID] == "第一次", "got %v %v", got, err)
}

func TestAttachmentDescriptions_OtherUserHidden(t *testing.T) {
	s, uid, other := attSetup(t)
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := chat.SetAttachmentDescription(ctx, tx, a.ID, "便當")
		return err
	})
	testdb.Require(t, err == nil, "set: %v", err)
	var got map[uuid.UUID]string
	var ok bool
	err = db.WithUserTx(ctx, s.Pool, other, func(tx pgx.Tx) (err error) {
		got, err = chat.AttachmentDescriptions(ctx, tx, []uuid.UUID{a.ID})
		if err != nil {
			return err
		}
		ok, err = chat.SetAttachmentDescription(ctx, tx, a.ID, "偷寫")
		return err
	})
	testdb.Require(t, err == nil && len(got) == 0 && !ok, "other user got %v ok=%v err=%v", got, ok, err)
}

// sendIn 以 uid 在對話 cid 新增一則引用 ids 的使用者訊息。
func sendIn(t *testing.T, pool *pgxpool.Pool, uid, cid uuid.UUID, ids ...uuid.UUID) {
	t.Helper()
	err := db.WithUserTx(context.Background(), pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(context.Background(), tx, uid, cid, "user", "看圖", ids, nil, "")
		return err
	})
	testdb.Require(t, err == nil, "append: %v", err)
}

func TestAttachmentsInConversation(t *testing.T) {
	s, uid, _ := attSetup(t)
	ctx := context.Background()
	cs := &chat.Service{Pool: s.Pool}
	conv, err := cs.CreateConversation(ctx, uid, "a")
	testdb.Require(t, err == nil, "conv: %v", err)
	other, err := cs.CreateConversation(ctx, uid, "b")
	testdb.Require(t, err == nil, "conv: %v", err)
	upload := func() uuid.UUID {
		a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
		testdb.Require(t, err == nil, "upload: %v", err)
		return a.ID
	}
	sent, unsent, elsewhere := upload(), upload(), upload()
	sendIn(t, s.Pool, uid, conv.ID, sent)
	sendIn(t, s.Pool, uid, other.ID, elsewhere)
	in := func(ids ...uuid.UUID) bool {
		var ok bool
		err := db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) (err error) {
			ok, err = chat.AttachmentsInConversation(ctx, tx, conv.ID, ids)
			return err
		})
		testdb.Require(t, err == nil, "in conversation: %v", err)
		return ok
	}
	testdb.Require(t, in(sent), "被本對話引用應為 true")
	testdb.Require(t, in(sent, sent), "重複的 id 仍為 true")
	testdb.Require(t, !in(unsent), "未送出應為 false")
	testdb.Require(t, !in(elsewhere), "另一對話應為 false")
	testdb.Require(t, !in(sent, unsent), "部分不在本對話應為 false")
}

func TestModelParts_LocalInline(t *testing.T) {
	s, uid, _ := attSetup(t)
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	parts, err := s.ModelParts(ctx, uid, []uuid.UUID{a.ID})
	testdb.Require(t, err == nil && len(parts) == 1, "parts %v err %v", parts, err)
	p := parts[0]
	testdb.Require(t, p.InlineData != nil && bytes.Equal(p.InlineData.Data, pngBytes) && p.InlineData.MIMEType == "image/png", "part %+v", p)
}

// uriStore 是實作 blob.URIer 的假儲存區。
type uriStore struct{ blob.Local }

func (uriStore) URI(key string) string { return "gs://bucket/attachments/" + key }

func TestModelParts_URIStore(t *testing.T) {
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	s := &chat.AttachmentService{Pool: pool, Blob: uriStore{blob.Local{Dir: t.TempDir()}}}
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	b, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	parts, err := s.ModelParts(ctx, uid, []uuid.UUID{b.ID, a.ID})
	testdb.Require(t, err == nil && len(parts) == 2, "parts %v err %v", parts, err)
	for _, p := range parts {
		testdb.Require(t, p.InlineData == nil && p.FileData != nil && strings.HasPrefix(p.FileData.FileURI, "gs://bucket/attachments/"+uid.String()+"/") && p.FileData.MIMEType == "image/png", "part %+v", p)
	}
	testdb.Require(t, parts[0].FileData.FileURI != parts[1].FileData.FileURI, "兩張應不同")
}

func TestModelParts_OtherUserNotFound(t *testing.T) {
	s, uid, other := attSetup(t)
	ctx := context.Background()
	a, err := s.Upload(ctx, uid, bytes.NewReader(pngBytes))
	testdb.Require(t, err == nil, "upload: %v", err)
	_, err = s.ModelParts(ctx, other, []uuid.UUID{a.ID})
	wantApp(t, err, "not_found", "")
}

func TestUpload_KeyHasUserPrefix(t *testing.T) {
	s, uid, _ := attSetup(t)
	_, key := uploadAtt(t, s, uid)
	testdb.Require(t, strings.HasPrefix(key, uid.String()+"/") && blob.ValidKey(key), "storage_key %q", key)
}

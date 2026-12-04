package chat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/auth/authtest"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

// blobFiles 回傳 dir 內的檔案數（含使用者資料夾內的檔案；空的使用者資料夾不算）。
func blobFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := blob.Local{Dir: dir}.List(context.Background(), func(blob.Object) error { n++; return nil })
	testdb.Require(t, err == nil, "list: %v", err)
	return n
}

func TestUpload_DeletesBlobWhenInsertFails(t *testing.T) {
	pool := testdb.New(t)
	dir := t.TempDir()
	s := &chat.AttachmentService{Pool: pool, Blob: blob.Local{Dir: dir}}
	// 不存在於 core.users 的使用者：寫入資料列時外鍵失敗。
	_, err := s.Upload(context.Background(), uuid.New(), bytes.NewReader(pngBytes))
	testdb.Require(t, err != nil, "upload should fail")
	testdb.Require(t, blobFiles(t, dir) == 0, "blob should be removed, found %d files", blobFiles(t, dir))
}

func TestDelete_Unreferenced(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, key := uploadAtt(t, s, uid)
	ctx := context.Background()
	testdb.Require(t, s.Delete(ctx, uid, a.ID) == nil, "delete should succeed")
	_, _, err := s.Open(ctx, uid, a.ID)
	wantApp(t, err, "not_found", "")
	_, err = s.Blob.Get(ctx, key)
	testdb.Require(t, errors.Is(err, blob.ErrNotFound), "blob should be gone, got %v", err)
}

func TestDelete_Referenced(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, key := uploadAtt(t, s, uid)
	referenceAtt(t, s, uid, a.ID)
	err := s.Delete(context.Background(), uid, a.ID)
	wantApp(t, err, "conflict", "")
	var ae *apperr.Error
	errors.As(err, &ae)
	testdb.Require(t, ae.Message == "附件已用於訊息，不能刪除", "message = %q", ae.Message)
	rc, err := s.Blob.Get(context.Background(), key)
	testdb.Require(t, err == nil, "blob should remain: %v", err)
	rc.Close()
}

func TestDelete_OtherUser(t *testing.T) {
	s, a, b := attSetup(t)
	att, _ := uploadAtt(t, s, a)
	wantApp(t, s.Delete(context.Background(), b, att.ID), "not_found", "")
	testdb.Require(t, attExists(t, s, att.ID), "other user's attachment must stay")
}

func TestAppendMessage_DeletedAttachment(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	ctx := context.Background()
	testdb.Require(t, s.Delete(ctx, uid, a.ID) == nil, "delete")
	conv, err := (&chat.Service{Pool: s.Pool}).CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "conversation: %v", err)
	err = db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(ctx, tx, uid, conv.ID, "user", "看圖", []uuid.UUID{a.ID}, nil, "")
		return err
	})
	wantApp(t, err, "not_found", "")
}

func TestAttachmentHandler_Delete(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{}, server.WithBlob(blob.Local{Dir: t.TempDir()}))
	do := func(method, path, user string, body *bytes.Buffer, ct string) *httptest.ResponseRecorder {
		if body == nil {
			body = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, body)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		req.Header.Set("Authorization", "Bearer test:"+user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	upload := func(user string) uuid.UUID {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		p, _ := mw.CreateFormFile("file", "a.png")
		p.Write(pngBytes)
		mw.Close()
		rec := do("POST", "/v1/attachments", user, &buf, mw.FormDataContentType())
		testdb.Require(t, rec.Code == http.StatusCreated, "upload: %d %s", rec.Code, rec.Body)
		var a chat.Attachment
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &a) == nil, "decode")
		return a.ID
	}

	id := upload("alice")
	rec := do("DELETE", "/v1/attachments/"+id.String(), "bob", nil, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user: %d %s", rec.Code, rec.Body)
	rec = do("DELETE", "/v1/attachments/"+id.String(), "alice", nil, "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "unreferenced: %d %s", rec.Code, rec.Body)

	id = upload("alice")
	var alice uuid.UUID
	err := pool.QueryRow(context.Background(), `SELECT core.ensure_user('alice')`).Scan(&alice)
	testdb.Require(t, err == nil, "ensure_user: %v", err)
	referenceAtt(t, &chat.AttachmentService{Pool: pool}, alice, id)
	rec = do("DELETE", "/v1/attachments/"+id.String(), "alice", nil, "")
	testdb.Require(t, rec.Code == http.StatusConflict, "referenced: %d %s", rec.Code, rec.Body)
}

func TestDelete_WaitsForConcurrentSend(t *testing.T) {
	s, uid, _ := attSetup(t)
	a, _ := uploadAtt(t, s, uid)
	ctx := context.Background()
	conv, err := (&chat.Service{Pool: s.Pool}).CreateConversation(ctx, uid, "scripted")
	testdb.Require(t, err == nil, "conversation: %v", err)

	sent := make(chan struct{})
	release := make(chan struct{})
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- db.WithUserTx(ctx, s.Pool, uid, func(tx pgx.Tx) error {
			if _, err := chat.AppendMessage(ctx, tx, uid, conv.ID, "user", "看圖", []uuid.UUID{a.ID}, nil, ""); err != nil {
				close(sent)
				return err
			}
			close(sent)
			<-release // 訊息已寫入但尚未提交
			return nil
		})
	}()
	<-sent
	released := false
	releaseSend := func() {
		if !released {
			released = true
			close(release)
			<-sendDone // 等送出的交易結束，連線歸還後測試才能清理資料庫
		}
	}
	t.Cleanup(releaseSend)

	delDone := make(chan error, 1)
	go func() { delDone <- s.Delete(ctx, uid, a.ID) }()
	select {
	case err := <-delDone:
		t.Fatalf("delete should wait for the send transaction, returned %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	released = true
	testdb.Require(t, <-sendDone == nil, "send failed")
	wantApp(t, <-delDone, "conflict", "")
}

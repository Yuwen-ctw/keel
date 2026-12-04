package tools_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/agent/tools"
	"keel/internal/blob"
	"keel/internal/chat"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

var tinyPNG = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0x0D, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1F, 0x15, 0xC4, 0x89}

func (f *fixture) upload() uuid.UUID {
	f.t.Helper()
	s := &chat.AttachmentService{Pool: f.pool, Blob: blob.Local{Dir: f.t.TempDir()}}
	a, err := s.Upload(f.ctx, f.uid, bytes.NewReader(tinyPNG))
	testdb.Require(f.t, err == nil, "upload: %v", err)
	return a.ID
}

func (f *fixture) description(id uuid.UUID) string {
	f.t.Helper()
	var m map[uuid.UUID]string
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) (err error) {
		m, err = chat.AttachmentDescriptions(f.ctx, tx, []uuid.UUID{id})
		return err
	})
	testdb.Require(f.t, err == nil, "descriptions: %v", err)
	return m[id]
}

func note(id uuid.UUID, d string) tools.NoteImagesArgs {
	return tools.NoteImagesArgs{Notes: []tools.ImageNote{{AttachmentID: id.String(), Description: d}}}
}

func TestNoteImages_Saves(t *testing.T) {
	f := setup(t)
	a, b := f.upload(), f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a, b}
	res, err := f.tb.NoteImages(f.ctx, tools.NoteImagesArgs{Notes: []tools.ImageNote{
		{AttachmentID: a.String(), Description: "便當一份"}, {AttachmentID: b.String(), Description: "收據 120 元"}}})
	testdb.Require(t, err == nil && res.Saved == 2, "res %+v err %v", res, err)
	testdb.Require(t, f.description(a) == "便當一份" && f.description(b) == "收據 120 元", "descriptions")
}

func TestNoteImages_NotCurrentMessage(t *testing.T) {
	f := setup(t)
	a := f.upload()
	_, err := f.tb.NoteImages(f.ctx, note(a, "x"))
	wantCode(t, err, "invalid")
	testdb.Require(t, f.description(a) == "", "不應寫入")
}

func TestNoteImages_AlreadyDescribed(t *testing.T) {
	f := setup(t)
	a := f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.NoteImages(f.ctx, note(a, "第一次"))
	testdb.Require(t, err == nil, "first: %v", err)
	_, err = f.tb.NoteImages(f.ctx, note(a, "第二次"))
	wantCode(t, err, "invalid")
	testdb.Require(t, f.description(a) == "第一次", "內容不變")
}

func TestNoteImages_TooLong(t *testing.T) {
	f := setup(t)
	a := f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.NoteImages(f.ctx, note(a, strings.Repeat("字", 1001)))
	wantCode(t, err, "invalid")
	_, err = f.tb.NoteImages(f.ctx, note(a, strings.Repeat("字", 1000)))
	testdb.Require(t, err == nil, "1000 字應可: %v", err)
}

func TestNoteImages_Blank(t *testing.T) {
	f := setup(t)
	a := f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.NoteImages(f.ctx, note(a, " \n "))
	wantCode(t, err, "invalid")
}

func TestNoteImages_DuplicateID(t *testing.T) {
	f := setup(t)
	a := f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.NoteImages(f.ctx, tools.NoteImagesArgs{Notes: []tools.ImageNote{
		{AttachmentID: a.String(), Description: "甲"}, {AttachmentID: a.String(), Description: "乙"}}})
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "不可重複"), "message %v", err)
	testdb.Require(t, f.description(a) == "", "不應寫入")
}

func TestNoteImages_InvalidText(t *testing.T) {
	f := setup(t)
	a := f.upload()
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.NoteImages(f.ctx, note(a, "有\x00空字元"))
	wantCode(t, err, "invalid")
	_, err = f.tb.NoteImages(f.ctx, note(a, "壞\xff編碼"))
	wantCode(t, err, "invalid")
	testdb.Require(t, f.description(a) == "", "不應寫入")
}

// viewSetup 讓 Toolbox 使用與上傳相同的附件服務，回傳上傳函式。
func (f *fixture) viewSetup() func(uid uuid.UUID) uuid.UUID {
	f.t.Helper()
	s := &chat.AttachmentService{Pool: f.pool, Blob: blob.Local{Dir: f.t.TempDir()}}
	f.tb.Attachments = s
	return func(uid uuid.UUID) uuid.UUID {
		a, err := s.Upload(f.ctx, uid, bytes.NewReader(tinyPNG))
		testdb.Require(f.t, err == nil, "upload: %v", err)
		return a.ID
	}
}

// send 以 uid 在對話 convID 新增一則引用 ids 的使用者訊息。
func (f *fixture) send(uid, convID uuid.UUID, ids ...uuid.UUID) {
	f.t.Helper()
	err := db.WithUserTx(f.ctx, f.pool, uid, func(tx pgx.Tx) error {
		_, err := chat.AppendMessage(f.ctx, tx, uid, convID, "user", "看圖", ids, nil, "")
		return err
	})
	testdb.Require(f.t, err == nil, "append: %v", err)
}

func view(ids ...uuid.UUID) tools.ViewImagesArgs {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = id.String()
	}
	return tools.ViewImagesArgs{AttachmentIDs: s}
}

func wantNotInConversation(t *testing.T, err error) {
	t.Helper()
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "只能重看本對話中的圖片"), "message %v", err)
}

func TestViewImages_UnsentAttachmentRejected(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	_, err := f.tb.ViewImages(f.ctx, view(upload(f.uid)))
	wantNotInConversation(t, err)
	_, err = f.tb.ViewImages(f.ctx, tools.ViewImagesArgs{AttachmentIDs: []string{"not-a-uuid"}})
	wantNotInConversation(t, err)
	testdb.Require(t, len(f.tb.TakePendingImages()) == 0, "不應有待附加圖片")
}

func TestViewImages_OtherConversationRejected(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	mine := upload(f.uid)
	f.send(f.uid, f.newConversation(f.uid), mine)
	_, err := f.tb.ViewImages(f.ctx, view(mine))
	wantNotInConversation(t, err)

	other := testdb.NewUser(t, f.pool)
	theirs := upload(other)
	f.send(other, f.newConversation(other), theirs)
	_, err = f.tb.ViewImages(f.ctx, view(theirs))
	wantNotInConversation(t, err)

	ok := upload(f.uid)
	f.send(f.uid, f.conv, ok)
	_, err = f.tb.ViewImages(f.ctx, view(ok, mine))
	wantNotInConversation(t, err)
	testdb.Require(t, len(f.tb.TakePendingImages()) == 0, "不應有待附加圖片")
}

func TestViewImages_TooMany(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	ids := make([]uuid.UUID, 5)
	for i := range ids {
		ids[i] = upload(f.uid)
	}
	f.send(f.uid, f.conv, ids...)
	_, err := f.tb.ViewImages(f.ctx, view(ids...))
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "圖片需為 1～4 個"), "message %v", err)
	_, err = f.tb.ViewImages(f.ctx, view())
	wantCode(t, err, "invalid")
	res, err := f.tb.ViewImages(f.ctx, view(ids[:4]...))
	testdb.Require(t, err == nil && res.Attached == 4, "4 個應可: %+v %v", res, err)
}

func TestViewImages_QueuesParts(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	a := upload(f.uid)
	f.send(f.uid, f.conv, a)
	res, err := f.tb.ViewImages(f.ctx, view(a))
	testdb.Require(t, err == nil && res.Attached == 1, "res %+v err %v", res, err)
	parts := f.tb.TakePendingImages()
	testdb.Require(t, len(parts) == 1 && parts[0].InlineData != nil && bytes.Equal(parts[0].InlineData.Data, tinyPNG), "parts %+v", parts)
	testdb.Require(t, len(f.tb.TakePendingImages()) == 0, "取過後應為空")
}

func TestViewImages_DuplicateRejected(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	a := upload(f.uid)
	f.send(f.uid, f.conv, a)
	_, err := f.tb.ViewImages(f.ctx, view(a, a))
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "同一張圖片不可重複"), "message %v", err)
	testdb.Require(t, len(f.tb.TakePendingImages()) == 0, "不應有待附加圖片")
}

func TestViewImages_CurrentMessageRejected(t *testing.T) {
	f := setup(t)
	upload := f.viewSetup()
	a := upload(f.uid)
	f.send(f.uid, f.conv, a)
	f.tb.CurrentAttachments = []uuid.UUID{a}
	_, err := f.tb.ViewImages(f.ctx, view(a))
	wantCode(t, err, "invalid")
	testdb.Require(t, strings.Contains(err.Error(), "這則訊息的圖片已附上，不必重看"), "message %v", err)
	testdb.Require(t, len(f.tb.TakePendingImages()) == 0, "不應有待附加圖片")
}

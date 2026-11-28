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

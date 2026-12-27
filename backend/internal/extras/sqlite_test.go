package extras

import (
	"context"
	"testing"

	"bryfo/internal/db"
	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

func TestExtrasNotesTemplatesAndPushPrefsSQLite(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB(sqlite): %v", err)
	}

	uid := uuid.New()
	accID := uuid.New()
	thID := uuid.New()
	now := dbx.NowUTC()
	if _, err := database.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.com', 'User')`, uid); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := database.Exec(ctx, `INSERT INTO mail_accounts (id, user_id, email, display_name, imap_host, smtp_host, username, secret_enc) VALUES ($1, $2, 'u@example.com', 'User', 'imap.example.com', 'smtp.example.com', 'u', X'01')`, accID, uid); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	if _, err := database.Exec(ctx, `INSERT INTO threads (id, user_id, account_id, thread_key, subject, last_message_at) VALUES ($1, $2, $3, 't1', 'Subj', $4)`, thID, uid, accID, now); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	svc := NewServiceWithDB(database)
	note, err := svc.CreateNote(ctx, uid, thID, "Follow up Friday", "amber", true)
	if err != nil || note.ID == uuid.Nil {
		t.Fatalf("CreateNote: note=%+v err=%v", note, err)
	}
	updated, err := svc.UpdateNote(ctx, uid, note.ID, "Updated note", "blue", false)
	if err != nil || updated.Content != "Updated note" || updated.IsPinned {
		t.Fatalf("UpdateNote: %+v err=%v", updated, err)
	}
	notes, err := svc.ListThreadNotes(ctx, uid, thID)
	if err != nil || len(notes) != 1 {
		t.Fatalf("ListThreadNotes: %+v err=%v", notes, err)
	}
	if err := svc.DeleteNote(ctx, uid, note.ID); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}

	tpl, err := svc.CreateTemplate(ctx, uid, "Greeting", "Hello", "<p>Hi!</p>")
	if err != nil || tpl.ID == uuid.Nil {
		t.Fatalf("CreateTemplate: %+v err=%v", tpl, err)
	}
	if _, err := svc.UpdateTemplate(ctx, uid, tpl.ID, "Greeting 2", "Hello 2", "<p>Updated</p>"); err != nil {
		t.Fatalf("UpdateTemplate: %v", err)
	}
	if err := svc.DeleteTemplate(ctx, uid, tpl.ID); err != nil {
		t.Fatalf("DeleteTemplate: %v", err)
	}

	push := NewPushServiceWithDB(database, nil, nil)
	saved, err := push.SavePushPreferences(ctx, uid, PushPreferences{
		Enabled:            true,
		PrimaryOnly:        true,
		HidePreview:        true,
		QuietHoursStart:    "22:00",
		QuietHoursEnd:      "07:00",
		Timezone:           "Asia/Shanghai",
		Locale:             "zh-CN",
		DisabledAccountIDs: []uuid.UUID{accID},
	})
	if err != nil || !saved.PrimaryOnly || len(saved.DisabledAccountIDs) != 1 || saved.DisabledAccountIDs[0] != accID {
		t.Fatalf("SavePushPreferences: %+v err=%v", saved, err)
	}
	loaded, err := push.GetPushPreferences(ctx, uid)
	if err != nil || loaded.Timezone != "Asia/Shanghai" || loaded.Locale != "zh-CN" {
		t.Fatalf("GetPushPreferences: %+v err=%v", loaded, err)
	}
}

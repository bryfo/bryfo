package settings

import (
	"context"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
)

func TestStoreSQLiteRoundTripAndSecrets(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB(sqlite): %v", err)
	}
	kr, err := crypto.NewKeyRing("1:ZGV2LWxvY2FsLW9ubHktMzItYnl0ZS1hZXMta2V5LTE=")
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	st := NewStoreWithDB(database, kr, &config.Config{DeploymentMode: "self_hosted"})
	if err := st.Set(ctx, "plain_key", "hello", false); err != nil {
		t.Fatalf("Set plain: %v", err)
	}
	if err := st.Set(ctx, "secret_key", "top-secret-value", true); err != nil {
		t.Fatalf("Set secret: %v", err)
	}

	// Verify fresh Store instance reads encrypted values back from SQLite cleanly.
	st2 := NewStoreWithDB(database, kr, &config.Config{DeploymentMode: "self_hosted"})
	v1, ok, err := st2.Get(ctx, "plain_key")
	if err != nil || !ok || v1 != "hello" {
		t.Fatalf("Get plain: v=%q ok=%v err=%v", v1, ok, err)
	}
	v2, ok, err := st2.Get(ctx, "secret_key")
	if err != nil || !ok || v2 != "top-secret-value" {
		t.Fatalf("Get secret: v=%q ok=%v err=%v", v2, ok, err)
	}

	if err := st2.Delete(ctx, "plain_key"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, ok, err = st2.Get(ctx, "plain_key")
	if err != nil || ok {
		t.Fatalf("expected deleted key absent, ok=%v err=%v", ok, err)
	}
}

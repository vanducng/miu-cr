package postgres

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/store"
)

func TestProviderAccountsSealKeysAndTrackLimits(t *testing.T) {
	s := openConsole(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `TRUNCATE provider_accounts, provider_limits RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	ps, err := s.ProviderAccountStore(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	const key = "test-key-000000000000-wxyz"
	in := store.ProviderAccount{Name: "Backup", Kind: "anthropic", BaseURL: "https://api.anthropic.com", Model: "m", Auth: "api_key", Enabled: true}
	a, err := ps.CreateProviderAccount(ctx, in, key)
	if err != nil || a.ID == 0 || a.KeyHint != "wxyz" {
		t.Fatalf("create = %+v %v", a, err)
	}
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, `SELECT sealed FROM provider_accounts`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(key)) {
		t.Fatalf("the key was stored in the clear: %v", err)
	}
	in.Name = "BACKUP"
	if _, err := ps.CreateProviderAccount(ctx, in, key); !errors.Is(err, store.ErrProviderAccountName) {
		t.Fatalf("duplicate name = %v", err)
	}

	a.Model = "m2"
	if ok, err := ps.UpdateProviderAccount(ctx, a, ""); err != nil || !ok {
		t.Fatalf("update = %v %v", ok, err)
	}
	if got, err := ps.ProviderAccountKey(ctx, a.ID); err != nil || got != key {
		t.Fatalf("an update without a key changed it: %q %v", got, err)
	}
	if ok, err := ps.UpdateProviderAccount(ctx, a, "second-key-0000000-abcd"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	list, err := ps.ListProviderAccounts(ctx)
	if err != nil || len(list) != 1 || list[0].Model != "m2" || list[0].KeyHint != "abcd" {
		t.Fatalf("list = %+v %v", list, err)
	}

	other, err := s.ProviderAccountStore(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ProviderAccountKey(ctx, a.ID); err == nil {
		t.Fatal("another master key opened the provider key")
	}
	b, err := ps.CreateProviderAccount(ctx, store.ProviderAccount{Name: "Other", Kind: "openai", BaseURL: "https://api.openai.com/v1", Model: "m", Auth: "api_key", Enabled: true}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE provider_accounts SET sealed=(SELECT sealed FROM provider_accounts WHERE id=$1) WHERE id=$2`, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.ProviderAccountKey(ctx, b.ID); err == nil {
		t.Fatal("a sealed key moved to another account still opened")
	}

	until := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	if err := s.SetProviderLimit(ctx, a.LimitKey(), store.ProviderLimit{Until: until, Reason: "rate_limited"}); err != nil {
		t.Fatal(err)
	}
	limits, err := s.ProviderLimits(ctx)
	if err != nil || !limits[a.LimitKey()].Until.Equal(until) {
		t.Fatalf("limits = %+v %v", limits, err)
	}
	if err := s.ClearProviderLimit(ctx, a.LimitKey()); err != nil {
		t.Fatal(err)
	}
	if limits, _ := s.ProviderLimits(ctx); len(limits) != 0 {
		t.Fatalf("cleared limits = %+v", limits)
	}
	if ok, err := ps.DeleteProviderAccount(ctx, a.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, _ := ps.UpdateProviderAccount(ctx, a, ""); ok {
		t.Fatal("a deleted account was updated")
	}
}

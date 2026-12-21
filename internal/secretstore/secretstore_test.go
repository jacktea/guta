package secretstore

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMemoryStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	if _, found, err := store.Get(ctx, "missing"); err != nil || found {
		t.Fatalf("Get missing = found=%v err=%v", found, err)
	}
	if err := store.Set(ctx, "k", "v"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	val, found, err := store.Get(ctx, "k")
	if err != nil || !found || val != "v" {
		t.Fatalf("Get = %q found=%v err=%v", val, found, err)
	}
	if err := store.Delete(ctx, "k"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, _ := store.Get(ctx, "k"); found {
		t.Fatalf("secret still present after delete")
	}
}

func TestKeychainStoreUsesSecurityCLIAndSupportsDeleteMissing(t *testing.T) {
	ctx := context.Background()
	values := map[string]string{}
	var calls [][]string
	runner := func(_ context.Context, name string, args ...string) ([]byte, int, error) {
		calls = append(calls, append([]string{name}, args...))
		if name != "security" || len(args) < 2 {
			t.Fatalf("unexpected command %s %v", name, args)
		}
		switch args[0] {
		case "add-generic-password":
			var account, secret string
			for i := 0; i < len(args); i++ {
				switch args[i] {
				case "-a":
					if i+1 < len(args) {
						account = args[i+1]
					}
				case "-w":
					if i+1 < len(args) {
						secret = args[i+1]
					}
				}
			}
			if account == "" || secret == "" {
				t.Fatalf("missing account/secret in %v", args)
			}
			values[account] = secret
			return nil, 0, nil
		case "find-generic-password":
			account := ""
			for i := 0; i < len(args); i++ {
				if args[i] == "-a" && i+1 < len(args) {
					account = args[i+1]
				}
			}
			val, ok := values[account]
			if !ok {
				return nil, 44, errors.New("not found")
			}
			return []byte(val + "\n"), 0, nil
		case "delete-generic-password":
			account := ""
			for i := 0; i < len(args); i++ {
				if args[i] == "-a" && i+1 < len(args) {
					account = args[i+1]
				}
			}
			if _, ok := values[account]; !ok {
				return nil, 44, errors.New("not found")
			}
			delete(values, account)
			return nil, 0, nil
		}
		t.Fatalf("unexpected security subcommand %v", args)
		return nil, 1, errors.New("unreachable")
	}
	store := NewKeychainStoreWithRunner("GotaTest", "darwin", runner)
	if err := store.Set(ctx, "webdav:v1:alice", "hunter2"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	val, found, err := store.Get(ctx, "webdav:v1:alice")
	if err != nil || !found || val != "hunter2" {
		t.Fatalf("Get = %q found=%v err=%v", val, found, err)
	}
	if got := strings.Join(calls[0], " "); !strings.Contains(got, "add-generic-password") || !strings.Contains(got, "-s GotaTest") || !strings.Contains(got, "-a webdav:v1:alice") {
		t.Fatalf("Set command = %s", got)
	}
	if err := store.Delete(ctx, "webdav:v1:alice"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "webdav:v1:alice"); err != nil {
		t.Fatalf("Delete missing should be nil: %v", err)
	}
	if _, found, err := store.Get(ctx, "webdav:v1:alice"); err != nil || found {
		t.Fatalf("Get after delete found=%v err=%v", found, err)
	}

	other := NewKeychainStoreWithRunner("GotaTest", "linux", runner)
	if err := other.Set(ctx, "k", "v"); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("non-darwin Set error = %v, want ErrUnsupportedPlatform", err)
	}
}

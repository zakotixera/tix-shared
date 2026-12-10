package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
)

type sampleCfg struct {
	NodeName string   `json:"node_name"`
	Workers  int      `json:"workers"`
	Tags     []string `json:"tags"`
	HTTP     struct {
		Timeout Duration `json:"timeout"`
	} `json:"http"`
}

func (c sampleCfg) Validate() error {
	if c.Workers <= 0 {
		return errx.New(errx.CodeInvalidArgument, "workers must be > 0")
	}
	return nil
}

func TestLoadJSONEnvOverlayAndAtomicStore(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"node_name":"shanghai-01","workers":8,"http":{"timeout":"450ms"}}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	t.Setenv("TIX_WORKERS", "16")
	t.Setenv("TIX_TAGS", "cn-east,residential,bilishow")
	t.Setenv("TIX_HTTP_TIMEOUT", "250ms")

	defaults := sampleCfg{Workers: 4}
	loaded, err := Load(cfgPath, defaults, "TIX")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.NodeName != "shanghai-01" || loaded.Workers != 16 || len(loaded.Tags) != 3 {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
	if loaded.HTTP.Timeout.Std() != 250*time.Millisecond {
		t.Fatalf("expected 250ms timeout override, got %v", loaded.HTTP.Timeout)
	}

	store, err := NewStore(loaded)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	var updated int
	store.OnChange(func(_, next sampleCfg) {
		updated = next.Workers
	})

	bad := loaded
	bad.Workers = 0
	if err := store.Update(bad); err == nil {
		t.Fatalf("expected validation failure on Workers=0")
	}

	good := loaded
	good.Workers = 32
	if err := store.Update(good); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if store.Get().Workers != 32 || updated != 32 {
		t.Fatalf("expected atomic store update to 32, got %d", store.Get().Workers)
	}
}

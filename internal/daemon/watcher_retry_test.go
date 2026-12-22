package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/earlvanze/umbrel-dropbox-client/internal/config"
)

func TestEnsureWatcherRetriesAfterFailedStart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "late")
	d := New(config.Config{Root: root, Watch: true}, testStore(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	events, stop := d.startWatcher(ctx)
	if events != nil || d.watching.Load() {
		t.Fatal("watcher should fail while its root is unavailable")
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	events, stop = d.ensureWatcher(ctx, events, stop)
	defer func() { stop() }()
	if events == nil || !d.watching.Load() {
		t.Fatal("watcher was not retried")
	}
	if same, _ := d.ensureWatcher(ctx, events, stop); same != events {
		t.Fatal("healthy watcher was replaced")
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case ev, ok := <-events:
		if !ok || filepath.Base(ev.Path) != "new.txt" {
			t.Fatalf("unexpected event %#v ok=%v", ev, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovered watcher delivered no events")
	}
}

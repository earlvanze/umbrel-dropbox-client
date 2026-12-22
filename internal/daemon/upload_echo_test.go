package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/earlvanze/umbrel-dropbox-client/internal/config"
	"github.com/earlvanze/umbrel-dropbox-client/internal/dropbox"
	"github.com/earlvanze/umbrel-dropbox-client/internal/state"
	"github.com/earlvanze/umbrel-dropbox-client/internal/watch"
)

// Dropbox reports our own upload back as a remote change. The next local edit
// must still be uploaded, whether it lands after that report or together with it.
func TestEditAfterOwnUploadIsNotSkipped(t *testing.T) {
	for _, tc := range []struct {
		name          string
		echoRev       string
		sameCycle     bool
		wantUploads   int
		wantConflicts int
	}{
		{"edit after the echo", "r1", false, 1, 0},
		{"edit in the same cycle as the echo", "r1", true, 1, 0},
		{"another device changed the file", "r2", true, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "book.xlsx")
			s := testStore(t)
			// What the upload worker records after publishing the first edit.
			if err := s.UpsertEntry(state.Entry{Path: "/book.xlsx", Rev: "r1", ContentHash: "first", State: "clean"}); err != nil {
				t.Fatal(err)
			}
			d := New(config.Config{Root: root, DryRun: true, Watch: true, RemoteDelta: true}, s, slog.New(slog.NewTextHandler(io.Discard, nil)))
			d.dirty = watch.NewDirtySet(root)
			d.remoteClient = fakeDaemonRemoteClient{pages: map[string]*dropbox.ListFolderResult{
				"":   {Entries: []dropbox.Metadata{{Tag: "file", PathLower: "/book.xlsx", Rev: tc.echoRev, ContentHash: "first"}}, Cursor: "c1"},
				"c1": {Cursor: "c2"},
			}}
			if !tc.sameCycle {
				if _, err := d.RunCycleIncremental(context.Background(), true); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(file, []byte("second edit"), 0600); err != nil {
				t.Fatal(err)
			}
			d.dirty.Add(file)
			stats, err := d.RunCycleIncremental(context.Background(), true)
			if err != nil {
				t.Fatal(err)
			}
			conflicts, err := s.ListConflicts(10)
			if err != nil {
				t.Fatal(err)
			}
			if stats.LocalUploadsQueued != tc.wantUploads || len(conflicts) != tc.wantConflicts {
				t.Fatalf("uploads=%d conflicts=%#v", stats.LocalUploadsQueued, conflicts)
			}
		})
	}
}

package state

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/earlvanze/umbrel-dropbox-client/internal/dropbox"
)

type fakeRemoteDeltaClient struct {
	listCalls     int
	continueCalls []string
	pages         map[string]*dropbox.ListFolderResult
}

func (f *fakeRemoteDeltaClient) ListFolder(ctx context.Context, path string, recursive bool) (*dropbox.ListFolderResult, error) {
	f.listCalls++
	return f.pages[""], nil
}

func (f *fakeRemoteDeltaClient) ListFolderContinue(ctx context.Context, cursor string) (*dropbox.ListFolderResult, error) {
	f.continueCalls = append(f.continueCalls, cursor)
	return f.pages[cursor], nil
}

func TestIngestRemoteDeltaPersistsCursorAfterApplyingFiles(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"":   {Entries: []dropbox.Metadata{{Tag: "file", PathLower: "/a.txt", Rev: "r1"}}, Cursor: "c1", HasMore: true},
		"c1": {Entries: []dropbox.Metadata{{Tag: "folder", PathLower: "/folder"}, {Tag: "file", PathLower: "/b.txt", Rev: "r2"}}, Cursor: "c2", HasMore: false},
	}}
	stats, err := s.IngestRemoteDelta(context.Background(), client, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.PreviousCursor != "" || stats.Cursor != "c2" || stats.Pages != 2 || stats.Entries != 3 || stats.AppliedFiles != 2 {
		t.Fatalf("stats=%#v", stats)
	}
	cursor, err := s.GetConfig(DropboxCursorKeyForPath(""))
	if err != nil {
		t.Fatal(err)
	}
	if cursor != "c2" {
		t.Fatalf("cursor=%q", cursor)
	}
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Entries != 2 || st.LastEvent == "" {
		t.Fatalf("status=%#v", st)
	}
}

func TestIngestRemoteDeltaUsesStoredCursor(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConfig(DropboxCursorKeyForPath(""), "stored"); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"stored": {Entries: []dropbox.Metadata{{Tag: "file", PathLower: "/changed.txt", Rev: "r3"}}, Cursor: "next", HasMore: false},
	}}
	stats, err := s.IngestRemoteDelta(context.Background(), client, "")
	if err != nil {
		t.Fatal(err)
	}
	if client.listCalls != 0 || len(client.continueCalls) != 1 || client.continueCalls[0] != "stored" {
		t.Fatalf("client=%#v", client)
	}
	if stats.PreviousCursor != "stored" || stats.Cursor != "next" || stats.AppliedFiles != 1 {
		t.Fatalf("stats=%#v", stats)
	}
}

func TestIngestRemoteDeltaPrunesDeletedPathAndDescendants(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/property/old.pdf", "/property/photos/a.jpg", "/other/keep.pdf"} {
		if err := s.UpsertEntry(Entry{Path: path, ContentHash: "hash", State: "remote_scanned"}); err != nil {
			t.Fatal(err)
		}
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"": {Entries: []dropbox.Metadata{{Tag: "deleted", PathLower: "/real estate/property"}}, Cursor: "next"},
	}}

	stats, err := s.IngestRemoteDelta(context.Background(), client, "/Real Estate")
	if err != nil {
		t.Fatal(err)
	}
	if stats.AppliedFiles != 0 || stats.DeletedEntries != 2 {
		t.Fatalf("stats=%#v", stats)
	}
	for _, path := range []string{"/property/old.pdf", "/property/photos/a.jpg"} {
		entry, err := s.EntryByPath(path)
		if err != nil || entry != nil {
			t.Fatalf("path=%q entry=%#v err=%v", path, entry, err)
		}
	}
	keep, err := s.EntryByPath("/other/keep.pdf")
	if err != nil || keep == nil {
		t.Fatalf("keep=%#v err=%v", keep, err)
	}
}

func TestIngestRemoteDeltaDoesNotPruneFilteredDeletion(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertEntry(Entry{Path: "/private/file.pdf", ContentHash: "hash", State: "remote_scanned"}); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"": {Entries: []dropbox.Metadata{{Tag: "deleted", PathLower: "/real estate/private/file.pdf"}}, Cursor: "next"},
	}}

	stats, err := s.IngestRemoteDeltaFilter(context.Background(), client, "/Real Estate", func(path string) bool {
		return path != "/private/file.pdf"
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.DeletedEntries != 0 {
		t.Fatalf("stats=%#v", stats)
	}
	entry, err := s.EntryByPath("/private/file.pdf")
	if err != nil || entry == nil {
		t.Fatalf("entry=%#v err=%v", entry, err)
	}
}

func TestIngestRemoteDeltaMetadataRespectsScope(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"": {Entries: []dropbox.Metadata{
			{Tag: "file", PathLower: "/allowed/a.txt", ContentHash: "a"},
			{Tag: "file", PathLower: "/excluded/b.txt", ContentHash: "b"},
		}, Cursor: "next"},
	}}
	stats, err := s.IngestRemoteDeltaFilter(context.Background(), client, "/", func(path string) bool {
		return path == "/allowed/a.txt"
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Entries != 2 || stats.AppliedFiles != 1 || len(stats.Metadata) != 1 || stats.Metadata[0].PathLower != "/allowed/a.txt" {
		t.Fatalf("stats=%#v", stats)
	}
}

func TestIngestRemoteDeltaStripsRemoteBase(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"": {Entries: []dropbox.Metadata{{Tag: "file", PathLower: "/obsidian/note.md", Rev: "r1"}}, Cursor: "c1", HasMore: false},
	}}
	stats, err := s.IngestRemoteDelta(context.Background(), client, "/Obsidian")
	if err != nil {
		t.Fatal(err)
	}
	if stats.AppliedFiles != 1 {
		t.Fatalf("stats=%#v", stats)
	}
	entry, err := s.EntryByPath("/note.md")
	if err != nil {
		t.Fatal(err)
	}
	if entry == nil || entry.Path != "/note.md" || entry.Rev != "r1" {
		t.Fatalf("entry=%#v", entry)
	}
	if full, err := s.EntryByPath("/obsidian/note.md"); err != nil || full != nil {
		t.Fatalf("full=%#v err=%v", full, err)
	}
}

func TestDropboxCursorKeyForPath(t *testing.T) {
	cases := map[string]string{
		"":          "dropbox_cursor:root",
		"/":         "dropbox_cursor:root",
		"Obsidian":  "dropbox_cursor:/obsidian",
		"/Obsidian": "dropbox_cursor:/obsidian",
	}
	for input, want := range cases {
		if got := DropboxCursorKeyForPath(input); got != want {
			t.Fatalf("key(%q)=%q want %q", input, got, want)
		}
	}
}

func TestIngestRemoteDeltaScopesCursorByRemotePath(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConfig(DropboxCursorKeyForPath("/other"), "other-cursor"); err != nil {
		t.Fatal(err)
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{
		"": {Entries: []dropbox.Metadata{{Tag: "file", PathLower: "/obsidian/note.md", Rev: "r1"}}, Cursor: "obsidian-cursor", HasMore: false},
	}}
	stats, err := s.IngestRemoteDelta(context.Background(), client, "/Obsidian")
	if err != nil {
		t.Fatal(err)
	}
	if stats.PreviousCursor != "" || stats.Cursor != "obsidian-cursor" || client.listCalls != 1 || len(client.continueCalls) != 0 {
		t.Fatalf("stats=%#v client=%#v", stats, client)
	}
	got, err := s.GetConfig(DropboxCursorKeyForPath("/Obsidian"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "obsidian-cursor" {
		t.Fatalf("obsidian cursor=%q", got)
	}
	other, err := s.GetConfig(DropboxCursorKeyForPath("/other"))
	if err != nil {
		t.Fatal(err)
	}
	if other != "other-cursor" {
		t.Fatalf("other cursor=%q", other)
	}
}

func TestIngestRemoteDeltaIgnoresOwnUploadEcho(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{Path: "/own.txt", Rev: "r1", ContentHash: "h", State: "clean"},
		{Path: "/edited.txt", Rev: "r1", ContentHash: "local edit", State: "local_scanned"},
		{Path: "/newer.txt", Rev: "r1", ContentHash: "h", State: "clean"},
		{Path: "/pending.txt", Rev: "r1", ContentHash: "h", State: "remote_scanned"},
		{Path: "/dir/moved.txt", Rev: "r1", ContentHash: "h", State: "clean"},
		{Path: "/caught-up.txt", Rev: "r2", ContentHash: "h", State: "clean"},
		{Path: "/changed-again.txt", Rev: "r1", ContentHash: "h", State: "clean"},
	} {
		if err := s.UpsertEntry(e); err != nil {
			t.Fatal(err)
		}
	}
	file := func(path, rev string) dropbox.Metadata {
		return dropbox.Metadata{Tag: "file", PathLower: path, Rev: rev, ContentHash: "h"}
	}
	client := &fakeRemoteDeltaClient{pages: map[string]*dropbox.ListFolderResult{"": {Cursor: "c1", Entries: []dropbox.Metadata{
		file("/own.txt", "r1"), file("/edited.txt", "r1"), file("/newer.txt", "r2"), file("/pending.txt", "r1"),
		{Tag: "deleted", PathLower: "/dir"}, file("/dir/moved.txt", "r1"),
		file("/caught-up.txt", "r1"), file("/caught-up.txt", "r2"),
		file("/changed-again.txt", "r1"), file("/changed-again.txt", "r2"),
	}}}}
	stats, err := s.IngestRemoteDelta(context.Background(), client, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.AppliedFiles != 5 || len(stats.Metadata) != 6 {
		t.Fatalf("stats=%#v", stats)
	}
	for path, want := range map[string]string{
		"/own.txt": "clean", "/edited.txt": "local_scanned", "/newer.txt": "remote_scanned", "/pending.txt": "remote_scanned", "/dir/moved.txt": "remote_scanned",
		"/caught-up.txt": "clean", "/changed-again.txt": "remote_scanned",
	} {
		got, err := s.EntryByPath(path)
		if err != nil || got == nil || got.State != want {
			t.Fatalf("%s: got %#v want state %s err=%v", path, got, want, err)
		}
	}
}

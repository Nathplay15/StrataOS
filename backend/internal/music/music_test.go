package music

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestApplyProbe(t *testing.T) {
	data := `{"streams":[{"codec_type":"audio","duration":"201.5"},{"codec_type":"video","disposition":{"attached_pic":1}}],
	"format":{"duration":"202.25","tags":{"TITLE":"Hey\u0000 Jude","ARTIST":"The Beatles","album":"Past Masters","album_artist":"The Beatles","track":"7/18","disc":"2/2","date":"1988-03-07","genre":"Rock"}}}`
	var tr Track
	if err := ApplyProbe(&tr, []byte(data)); err != nil {
		t.Fatal(err)
	}
	if tr.Title != "Hey Jude" || tr.Artist != "The Beatles" || tr.Album != "Past Masters" || tr.Track != 7 || tr.Disc != 2 || tr.Year != 1988 || !tr.Pic || tr.Duration != 202.25 || tr.Genre != "Rock" {
		t.Fatalf("%+v", tr)
	}
	// Ogg: tags on the stream.
	var o Track
	if err := ApplyProbe(&o, []byte(`{"streams":[{"codec_type":"audio","duration":"10","tags":{"TITLE":"A","ARTIST":"B","TRACKNUMBER":"3"}}],"format":{}}`)); err != nil {
		t.Fatal(err)
	}
	if o.Title != "A" || o.Artist != "B" || o.Track != 3 || o.Duration != 10 {
		t.Fatalf("%+v", o)
	}
	if err := ApplyProbe(&o, []byte(`{"streams":[{"codec_type":"video"}],"format":{}}`)); err == nil {
		t.Fatal("a file without sound is not a song")
	}
	if err := ApplyProbe(&o, []byte(`not json`)); err == nil {
		t.Fatal("bad json accepted")
	}
}

func TestGuess(t *testing.T) {
	root := "/srv/Music"
	tr := Track{Path: "/srv/Music/Queen/A Night at the Opera/11 - Bohemian Rhapsody.mp3"}
	Guess(&tr, root)
	if tr.Title != "Bohemian Rhapsody" || tr.Track != 11 || tr.Album != "A Night at the Opera" || tr.Artist != "Queen" {
		t.Fatalf("%+v", tr)
	}
	tr = Track{Path: "/srv/Music/Abba - Waterloo.flac"}
	Guess(&tr, root)
	if tr.Title != "Waterloo" || tr.Artist != "Abba" || tr.Album != "" {
		t.Fatalf("%+v", tr)
	}
	// Tags read by ffprobe stay.
	tr = Track{Path: "/srv/Music/x/y.mp3", Title: "Real", Artist: "Tagged"}
	Guess(&tr, root)
	if tr.Title != "Real" || tr.Artist != "Tagged" || tr.Album != "x" {
		t.Fatalf("%+v", tr)
	}
}

func TestGroupAndMatch(t *testing.T) {
	tracks := []Track{
		{ID: "1", Path: "/m/a/1.mp3", Title: "One", Artist: "Zed", Album: "First", Track: 2, Duration: 10},
		{ID: "2", Path: "/m/a/2.mp3", Title: "Two", Artist: "Zed", Album: "first", Track: 1, Duration: 5, Pic: true},
		{ID: "3", Path: "/m/b/3.mp3", Title: "Été", Artist: "Ana", AlbumArtist: "Ana", Album: "Sun", Year: 2001},
		{ID: "4", Path: "/m/c/4.mp3", Title: "Loose", Artist: "Ana"},
	}
	al, ar := Group(tracks)
	if len(al) != 3 || len(ar) != 2 {
		t.Fatalf("albums %+v artists %+v", al, ar)
	}
	if ar[0].Name != "Ana" || ar[0].Albums != 2 || ar[1].Tracks != 2 {
		t.Fatalf("%+v", ar)
	}
	var first Album
	for _, a := range al {
		if strings.EqualFold(a.Name, "first") {
			first = a
		}
	}
	if first.Tracks != 2 || first.Duration != 15 || first.Cover != "2" {
		t.Fatalf("album with a picture: %+v", first)
	}
	list := slices.Clone(tracks[:2])
	SortAlbumOrder(list)
	if list[0].ID != "2" {
		t.Fatalf("order %+v", list)
	}
	if !Match(tracks[2], "ete ana") || Match(tracks[2], "zed") {
		t.Fatal("search ignores accents and needs every word")
	}
}

func TestScan(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Music")
	_ = os.MkdirAll(filepath.Join(root, "Artist", "Album"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	for _, f := range []string{"Artist/Album/01 - Song.mp3", "Artist/Album/cover.jpg", ".hidden/x.mp3", "notes.txt"} {
		_ = os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644)
	}
	_ = os.Symlink("/etc/passwd", filepath.Join(root, "link.mp3"))
	probed := 0
	canProbe = func() bool { return true }
	probe = func(ctx context.Context, p string) ([]byte, error) {
		probed++
		return []byte(`{"streams":[{"codec_type":"audio"}],"format":{"duration":"3","tags":{"title":"Tagged song"}}}`), nil
	}
	t.Cleanup(func() { canProbe = func() bool { return false } })
	x := NewIndex(filepath.Join(dir, "data"))
	n, err := x.Scan(context.Background(), []string{root}, t.Logf)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	tr := x.List(nil)[0]
	if tr.Title != "Tagged song" || tr.Album != "Album" || tr.Artist != "Artist" || !tr.Tagged || tr.ID != TrackID(tr.Path) {
		t.Fatalf("%+v", tr)
	}
	// Unchanged: not read again; the saved index is loaded back.
	if _, err := x.Scan(context.Background(), []string{root}, t.Logf); err != nil || probed != 1 {
		t.Fatalf("probed %d times", probed)
	}
	y := NewIndex(filepath.Join(dir, "data"))
	if got, ok := y.Get(tr.ID); !ok || got.Title != "Tagged song" {
		t.Fatalf("reloaded %+v", got)
	}
	if len(x.List(func(string) bool { return false })) != 0 {
		t.Fatal("allow not applied")
	}
	if folderCover(tr.Path) != filepath.Join(root, "Artist", "Album", "cover.jpg") {
		t.Fatal("folder cover not found")
	}
}

func TestCoverWithoutFFmpeg(t *testing.T) {
	dir := t.TempDir()
	song := filepath.Join(dir, "a.mp3")
	_ = os.WriteFile(song, []byte("x"), 0o644)
	canConvert = func() bool { return false }
	t.Cleanup(func() { canConvert = func() bool { return true } })
	if _, _, err := Cover(context.Background(), Track{Path: song, Pic: true}, filepath.Join(dir, "c")); !errors.Is(err, ErrNoCover) {
		t.Fatalf("embedded picture without ffmpeg: %v", err)
	}
	// A folder picture that is not a picture is refused.
	_ = os.WriteFile(filepath.Join(dir, "cover.jpg"), []byte("<html>"), 0o644)
	if _, _, err := Cover(context.Background(), Track{Path: song}, filepath.Join(dir, "c")); !errors.Is(err, ErrNoCover) {
		t.Fatalf("html as cover: %v", err)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...)
	_ = os.WriteFile(filepath.Join(dir, "cover.jpg"), png, 0o644)
	p, ct, err := Cover(context.Background(), Track{Path: song}, filepath.Join(dir, "c"))
	if err != nil || ct != "image/png" || p != filepath.Join(dir, "cover.jpg") {
		t.Fatalf("%s %s %v", p, ct, err)
	}
}

func TestLists(t *testing.T) {
	l, err := OpenLists(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alice, bob, carol := Who{User: "alice"}, Who{User: "bob", Groups: []string{"family"}}, Who{User: "carol"}
	name := "Road trip"
	p, err := l.Create(alice, Edit{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Get(p.ID, bob); !errors.Is(err, ErrNotFound) {
		t.Fatal("private playlist visible to another account")
	}
	tracks := []string{"/a.mp3", "/b.mp3"}
	if _, err := l.Update(p.ID, bob, Edit{Tracks: &tracks}); !errors.Is(err, ErrNotFound) {
		t.Fatal("another account changed a private playlist")
	}
	yes := func(string) bool { return true }
	if _, err := l.SetShare(p.ID, bob, Share{Users: []string{"bob"}}, yes, yes); !errors.Is(err, ErrNotFound) {
		t.Fatal("share by a stranger")
	}
	if _, err := l.SetShare(p.ID, alice, Share{Groups: []string{"family"}}, yes, yes); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Get(p.ID, bob); err != nil || got.Name != name {
		t.Fatalf("group share: %v", err)
	}
	if _, err := l.Get(p.ID, carol); !errors.Is(err, ErrNotFound) {
		t.Fatal("outside the group")
	}
	if _, err := l.Update(p.ID, bob, Edit{Tracks: &tracks}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only share changed: %v", err)
	}
	if _, err := l.SetShare(p.ID, alice, Share{Groups: []string{"family"}, Edit: true}, yes, yes); err != nil {
		t.Fatal(err)
	}
	up, err := l.Update(p.ID, bob, Edit{Tracks: &tracks})
	if err != nil || len(up.Tracks) != 2 || up.UpdatedBy != "bob" {
		t.Fatalf("%+v %v", up, err)
	}
	other := "Mine now"
	if _, err := l.Update(p.ID, bob, Edit{Name: &other}); !errors.Is(err, ErrOwner) {
		t.Fatal("renamed by a non-owner")
	}
	if _, err := l.Update(p.ID, alice, Edit{Name: &other, Rev: 1}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision accepted")
	}
	if err := l.Delete(p.ID, bob); !errors.Is(err, ErrOwner) {
		t.Fatal("deleted by a non-owner")
	}
	empty := " "
	if _, err := l.Create(alice, Edit{Name: &empty}); err == nil {
		t.Fatal("empty name")
	}
	long := strings.Repeat("x", MaxName+1)
	if _, err := l.Create(alice, Edit{Name: &long}); err == nil {
		t.Fatal("long name")
	}
	if _, err := l.SetShare(p.ID, alice, Share{Users: []string{"ghost"}}, func(string) bool { return false }, yes); err == nil {
		t.Fatal("unknown account accepted")
	}
	// Favourites.
	_ = l.SetFavorite("bob", "/a.mp3", true)
	_ = l.SetFavorite("bob", "/b.mp3", true)
	_ = l.SetFavorite("bob", "/a.mp3", true)
	if f := l.Favorites("bob"); !slices.Equal(f, []string{"/a.mp3", "/b.mp3"}) {
		t.Fatalf("%v", f)
	}
	_ = l.SetFavorite("bob", "/a.mp3", false)
	if f := l.Favorites("bob"); !slices.Equal(f, []string{"/b.mp3"}) || len(l.Favorites("alice")) != 0 {
		t.Fatalf("%v", f)
	}
	// Backup and import into another store.
	b := l.Export()
	l2, _ := OpenLists(t.TempDir())
	for _, p := range b.Playlists {
		if err := l2.Import(p); err != nil {
			t.Fatal(err)
		}
	}
	if !l2.Has(p.ID) {
		t.Fatal("import")
	}
	// A deleted account takes its playlists and favourites with it.
	l.ForgetUser("alice")
	l.ForgetUser("bob")
	if l.Has(p.ID) || len(l.Favorites("bob")) != 0 {
		t.Fatal("forget user")
	}
	// Saved on disk.
	l3, err := OpenLists(filepath.Dir(l2.file))
	if err != nil || !l3.Has(p.ID) {
		t.Fatalf("reload %v", err)
	}
}

func TestGenresAndFolders(t *testing.T) {
	tracks := []Track{
		{ID: "1", Path: "/m/a/1.mp3", Album: "A", Genre: "Rock"},
		{ID: "2", Path: "/m/a/2.mp3", Album: "A", Genre: " rock ", Pic: true},
		{ID: "3", Path: "/m/b/3.mp3", Album: "B", Genre: "Électro"},
		{ID: "4", Path: "/m/b/4.mp3", Album: "C", Genre: "Rock"},
		{ID: "5", Path: "/m/c/5.mp3"},
	}
	g := Genres(tracks)
	if len(g) != 2 || g[0].Name != "Électro" || g[1].Name != "Rock" || g[1].Tracks != 3 || g[1].Albums != 2 || g[1].Cover != "2" {
		t.Fatalf("genres %+v", g)
	}
	f := Folders(tracks)
	if len(f) != 3 || f[0].Path != "/m/a" || f[0].Tracks != 2 || f[0].Cover != "2" || f[2].Path != "/m/c" {
		t.Fatalf("folders %+v", f)
	}
	if GenreKey(" Rock  ") != GenreKey("rock") {
		t.Fatal("genre key")
	}
}

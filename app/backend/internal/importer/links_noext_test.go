package importer

import (
	"os"
	"path/filepath"
	"testing"
)

// A streaming mount (infinidysk) names its files by id, with no extension:
// a .mkv link to one that opens like media is followed, one to any other
// extensionless file (a key, /etc/passwd) is not.
func TestLinkedFileExtensionlessTarget(t *testing.T) {
	old := FollowLinks
	FollowLinks = true
	defer func() { FollowLinks = old }()
	root := t.TempDir()
	ids, dl := filepath.Join(root, ".ids", "0", "1"), filepath.Join(root, "completed-symlinks")
	for _, d := range []string{ids, dl} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	video, secret := filepath.Join(ids, "8f2c-uuid"), filepath.Join(ids, "id_rsa")
	if os.WriteFile(video, []byte("\x1a\x45\xdf\xa3 matroska"), 0o666) != nil ||
		os.WriteFile(secret, []byte("-----BEGIN KEY-----"), 0o666) != nil {
		t.Fatal("write")
	}
	good, evil := filepath.Join(dl, "DIG.S01E01.mkv"), filepath.Join(dl, "Evil.S01E01.mkv")
	if os.Symlink(video, good) != nil || os.Symlink(secret, evil) != nil {
		t.Skip("links not available here")
	}
	if _, ok := LinkedFile(good); !ok {
		t.Fatalf("a link to an extensionless media file was refused: %s", LinkRefused(good))
	}
	if _, ok := LinkedFile(evil); ok {
		t.Fatal("a .mkv link to an extensionless non-media file was followed")
	}
	if LinkRefused(evil) == "" || LinkRefused(good) != "" {
		t.Fatal("LinkRefused gave the wrong answer")
	}
	// The 1.3.23 library check: a link in the Library to such a target counts.
	lib := filepath.Join(root, "library", "tv", "DIG", "Season 1")
	if err := os.MkdirAll(lib, 0o777); err != nil {
		t.Fatal(err)
	}
	placed := filepath.Join(lib, "DIG - S01E01.mkv")
	if err := os.Symlink(video, placed); err != nil {
		t.Fatal(err)
	}
	if !InsideRealFile(filepath.Join(root, "library", "tv"), placed) {
		t.Fatal("a Library link to a streaming mount was taken as outside the Library")
	}
}

func TestMediaMagic(t *testing.T) {
	ts := make([]byte, 200)
	ts[0], ts[188] = 0x47, 0x47
	for _, b := range [][]byte{[]byte("\x1a\x45\xdf\xa3"), []byte("\x00\x00\x00\x20ftypisom"), []byte("RIFF...."), ts} {
		if !mediaMagic(b) {
			t.Fatalf("%q not seen as media", b[:4])
		}
	}
	for _, b := range [][]byte{nil, []byte("G text file"), []byte("SQLite format 3\x00"), []byte("root:x:0:0")} {
		if mediaMagic(b) {
			t.Fatalf("%q seen as media", b)
		}
	}
}

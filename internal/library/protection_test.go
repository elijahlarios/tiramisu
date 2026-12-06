package library

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"tiramisu/internal/catalog/tmdb"
	"tiramisu/internal/metadb"
	"tiramisu/internal/protection"
)

const policyHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type policyTorrent struct {
	files         []FileStat
	adds, removes int
}

func (b *policyTorrent) AddTorrent(context.Context, string, string) (string, error) {
	b.adds++
	return policyHash, nil
}
func (b *policyTorrent) GetTorrentInfo(context.Context, string, int) (*TorrentStats, error) {
	return &TorrentStats{FileStats: b.files}, nil
}
func (b *policyTorrent) RemoveTorrent(context.Context, string) error           { b.removes++; return nil }
func (b *policyTorrent) ListTorrentRefs(context.Context) ([]TorrentRef, error) { return nil, nil }

func TestLibraryProtectionDoesNotExposeRejectedFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		p     protection.Config
		files []FileStat
		ok    bool
	}{
		{"legacy", protection.Config{}, []FileStat{{ID: 1, Path: "movie.mkv", Length: 2 << 30}, {ID: 2, Path: "extra.exe", Length: 2}}, true},
		{"unsafe attachment", protection.Config{SuspiciousFiles: true}, []FileStat{{ID: 1, Path: "movie.mkv", Length: 2 << 30}, {ID: 2, Path: "extra.exe", Length: 2}}, false},
		{"actual size", protection.Config{MovieSize: &protection.SizeRange{MaxGB: 1}}, []FileStat{{ID: 1, Path: "movie.mkv", Length: 2 << 30}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			b := &policyTorrent{files: tc.files}
			m := New(Config{MoviesDir: root, GoStorm: b, Protection: tc.p, GoStormURL: "http://test", Logger: log.New(io.Discard, "", 0)})
			result, err := m.Add(context.Background(), AddRequest{Hash: policyHash, Title: "Movie", Year: 2021})
			if (err == nil) != tc.ok {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			entries, _ := os.ReadDir(root)
			if (len(entries) > 0) != tc.ok {
				t.Fatalf("unexpected stubs: %v", entries)
			}
			if !tc.ok && b.removes != 1 {
				t.Fatalf("rejected release not released: %d", b.removes)
			}
		})
	}
}

func TestLibraryStrictIdentityAndFutureMovie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "tt9999999") {
			fmt.Fprint(w, `{"movie_results":[{"id":2,"title":"Future","release_date":"2099-01-01"}]}`)
			return
		}
		fmt.Fprint(w, `{"movie_results":[{"id":1,"title":"Dune","original_title":"Dune","release_date":"2021-01-01"}]}`)
	}))
	defer server.Close()
	old := tmdb.SetBaseURLForTest(server.URL)
	defer tmdb.SetBaseURLForTest(old)
	root := t.TempDir()
	b := &policyTorrent{files: []FileStat{{ID: 1, Path: "Other.1984.mkv", Length: 12 << 30}}}
	m := New(Config{MoviesDir: root, GoStorm: b, Protection: protection.Config{StrictIdentity: true, Availability: "released"}, Logger: log.New(io.Discard, "", 0)})
	_, err := m.Add(context.Background(), AddRequest{Hash: policyHash, Title: "Dune", Year: 2021, IMDB: "tt1160419", ReleaseTitle: "Dune.2021.2160p"})
	if err == nil || b.adds != 1 || b.removes != 1 {
		t.Fatalf("wrong contents accepted: %v %+v", err, b)
	}
	_, err = m.Add(context.Background(), AddRequest{Hash: policyHash, Title: "Future", Year: 2099, IMDB: "tt9999999", ReleaseTitle: "Future.2099.2160p"})
	if err == nil || b.adds != 1 {
		t.Fatal("future movie reached engine")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("wrote rejected stubs")
	}
}

func TestTVAvailabilityPreflightsWholePack(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/find/") {
			fmt.Fprint(w, `{"tv_results":[{"id":1,"name":"Show","first_air_date":"2020-01-01"}]}`)
			return
		}
		fmt.Fprint(w, `{"episodes":[{"episode_number":1,"air_date":"2020-01-01"},{"episode_number":2,"air_date":"2099-01-01"}]}`)
	}))
	defer server.Close()
	old := tmdb.SetBaseURLForTest(server.URL)
	defer tmdb.SetBaseURLForTest(old)
	db, err := metadb.New(filepath.Join(t.TempDir(), "state.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	b := &policyTorrent{files: []FileStat{{ID: 1, Path: "Show.S01E01.mkv", Length: 2 << 30}, {ID: 2, Path: "Show.S01E02.mkv", Length: 2 << 30}}}
	m := New(Config{TVDir: root, GoStorm: b, Registry: db, Protection: protection.Config{Availability: "released"}, Logger: log.New(io.Discard, "", 0)})
	_, err = m.Add(context.Background(), AddRequest{Type: "tv", Hash: policyHash, Title: "Show", Season: 1, IMDB: "tt1234567"})
	if err == nil {
		t.Fatal("future episode accepted")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("partially committed pack")
	}
}

func TestProtectionRejectionKeepsSharedTorrent(t *testing.T) {
	db, err := metadb.New(filepath.Join(t.TempDir(), "state.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertEpisode("other_s01e01", metadb.EpisodeEntry{Hash: policyHash, FilePath: "other.mkv"}); err != nil {
		t.Fatal(err)
	}
	b := &policyTorrent{files: []FileStat{{ID: 1, Path: "Movie.mkv", Length: 2 << 30}, {ID: 2, Path: "run.exe", Length: 2}}}
	m := New(Config{MoviesDir: t.TempDir(), Registry: db, GoStorm: b, Protection: protection.Config{SuspiciousFiles: true}, Logger: log.New(io.Discard, "", 0)})
	if _, err := m.Add(context.Background(), AddRequest{Hash: policyHash, Title: "Movie"}); err == nil {
		t.Fatal("unsafe release accepted")
	}
	if b.removes != 0 {
		t.Fatal("removed a torrent referenced by another episode")
	}
}

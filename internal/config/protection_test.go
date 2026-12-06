package config

import (
	"encoding/json"
	"testing"
)

func TestProtectionDocumentAndPatch(t *testing.T) {
	cfg, err := Resolve([]byte(`{}`), Env{})
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.MediaProtection
	if p.StrictIdentity || p.SuspiciousFiles || p.Queue != nil || p.MovieSize != nil || p.EpisodeSize != nil || p.SeasonPackSize != nil {
		t.Fatal("legacy defaults changed")
	}
	next, err := cfg.Patch([]byte(`{"media_protection":{"strict_identity":true,"queue":{},"episode_size":{"min_gb":0.25,"max_gb":8}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !next.MediaProtection.Queue.Audit() {
		t.Fatal("empty queue is not audit")
	}
	doc, err := Document(next)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Resolve(doc, Env{})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MediaProtection.EpisodeSize.MinGB != .25 || !loaded.MediaProtection.StrictIdentity {
		t.Fatal("lost policy on round trip")
	}
	next, err = next.Patch([]byte(`{"media_protection":{"episode_size":{"min_gb":0}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if next.MediaProtection.EpisodeSize.MinGB != 0 || next.MediaProtection.EpisodeSize.MaxGB != 8 {
		t.Fatal("partial patch did not preserve explicit zero or max")
	}
	before, _ := json.Marshal(cfg)
	for _, raw := range []string{`{"media_protection":{"queue":{"mode":"delete"}}}`, `{"media_protection":{"movie_size":{"min_gb":9,"max_gb":2}}}`, `{"media_protection":{"availability":"typo"}}`} {
		if _, err := cfg.Patch([]byte(raw)); err == nil {
			t.Errorf("patch accepted %s", raw)
		}
		if _, err := Resolve([]byte(raw), Env{}); err == nil {
			t.Errorf("document accepted %s", raw)
		}
	}
	after, _ := json.Marshal(cfg)
	if string(before) != string(after) {
		t.Fatal("patch mutated original")
	}
}

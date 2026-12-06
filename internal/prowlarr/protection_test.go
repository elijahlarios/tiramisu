package prowlarr

import "testing"

func TestReturnedIMDbEvidenceIsPreserved(t *testing.T) {
	c := NewClient(ConfigProwlarr{})
	s := c.toStream(ProwlarrResult{Title: "Film", IMDBID: 87182, Size: 10 << 30})
	if s.IMDBID != "tt0087182" || s.SizeGB != 10 || s.SizeIsFile {
		t.Fatalf("wrong evidence: %+v", s)
	}
	s = c.toStream(ProwlarrResult{Title: "Film"})
	if s.IMDBID != "" {
		t.Fatal("invented IMDb evidence")
	}
}

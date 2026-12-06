// Package protection applies optional release admission policy without touching library state.
package protection

import (
	"fmt"
	"golang.org/x/text/unicode/norm"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Config struct {
	StrictIdentity  bool `json:"strict_identity"`
	SuspiciousFiles bool `json:"suspicious_files"`
	// Availability is empty/off, released, or digital_physical; dates are checked in UTC.
	Availability    string       `json:"availability"`
	ReleaseRegion   string       `json:"release_region"`
	AudioPreference string       `json:"audio_preference"` // empty/off, standard, descriptive
	MovieSize       *SizeRange   `json:"movie_size,omitempty"`
	EpisodeSize     *SizeRange   `json:"episode_size,omitempty"`
	SeasonPackSize  *SizeRange   `json:"season_pack_size,omitempty"`
	Queue           *QueueConfig `json:"queue,omitempty"`
}

type SizeRange struct {
	MinGB float64 `json:"min_gb"`
	MaxGB float64 `json:"max_gb"` // zero means no upper bound; GB here is GiB
}

// QueueConfig overrides the existing reaper. An omitted block preserves legacy behavior.
type QueueConfig struct {
	Mode         string `json:"mode"` // empty/audit, off, replace; never delete without a replacement
	Failures     int    `json:"failures"`
	MinSpanHours int    `json:"min_span_hours"`
}

func (q *QueueConfig) Thresholds() (int, time.Duration) {
	failures, hours := 3, 24
	if q != nil {
		if q.Failures > 0 {
			failures = q.Failures
		}
		if q.MinSpanHours > 0 {
			hours = q.MinSpanHours
		}
	}
	return failures, time.Duration(hours) * time.Hour
}

func (q *QueueConfig) Audit() bool          { return q != nil && (q.Mode == "" || q.Mode == "audit") }
func (q *QueueConfig) Off() bool            { return q != nil && q.Mode == "off" }
func (q *QueueConfig) KeepUnreplaced() bool { return q != nil }

func (c Config) Validate() error {
	switch c.Availability {
	case "", "off", "released", "digital_physical":
	default:
		return fmt.Errorf("invalid availability %q", c.Availability)
	}
	switch c.AudioPreference {
	case "", "off", "standard", "descriptive":
	default:
		return fmt.Errorf("invalid audio_preference %q", c.AudioPreference)
	}
	if c.ReleaseRegion != "" && !regionCode.MatchString(c.ReleaseRegion) {
		return fmt.Errorf("release_region must be a two-letter uppercase country code")
	}
	for _, r := range []*SizeRange{c.MovieSize, c.EpisodeSize, c.SeasonPackSize} {
		if r != nil && (math.IsNaN(r.MinGB) || math.IsNaN(r.MaxGB) || math.IsInf(r.MinGB, 0) || math.IsInf(r.MaxGB, 0) || r.MinGB < 0 || r.MaxGB < 0 || (r.MaxGB > 0 && r.MinGB > r.MaxGB)) {
			return fmt.Errorf("size limits must be finite, nonnegative, and min <= max")
		}
	}
	if q := c.Queue; q != nil {
		switch q.Mode {
		case "", "audit", "off", "replace":
		default:
			return fmt.Errorf("invalid queue mode %q", q.Mode)
		}
		if q.Failures < 0 || q.MinSpanHours < 0 || q.MinSpanHours > 87600 {
			return fmt.Errorf("invalid queue threshold")
		}
	}
	return nil
}

// Allows defers unknown listing sizes until metadata; actual file sizes must be known.
func (r *SizeRange) Allows(gb float64, metadata bool) bool {
	if r == nil {
		return true
	}
	if gb <= 0 {
		return !metadata && gb == 0
	}
	return !math.IsNaN(gb) && !math.IsInf(gb, 0) && gb >= r.MinGB && (r.MaxGB == 0 || gb <= r.MaxGB)
}

type Identity struct {
	Titles  []string
	Year    int
	IMDB    string
	TV      bool
	Season  int
	Episode int
}

var (
	regionCode         = regexp.MustCompile(`^[A-Z]{2}$`)
	multiEpisodeSuffix = regexp.MustCompile(`(?i)^(?:e[0-9]|[-+ ]e?[0-9])`)
	validIMDB          = regexp.MustCompile(`^tt[0-9]{7,10}$`)
	yearMarker         = regexp.MustCompile(`((?:18|19|20|21)[0-9]{2})`)
	episodeMarker      = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])s([0-9]{1,2})(?:e([0-9]{1,3}))?`)
	imdbMarker         = regexp.MustCompile(`(?i)tt[0-9]+`)
	descriptiveMarker  = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:audio[ ._-]+descri(?:ption|ptive|bed)|descriptive[ ._-]+audio|visually[ ._-]+impaired)(?:$|[^a-z])`)
)

func normalized(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(norm.NFKD.String(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Match requires an exact title prefix and year; absent IMDb evidence is allowed, conflicting evidence is not.
func (c Config) Match(release, candidateIMDB string, want Identity) error {
	if !c.StrictIdentity {
		return nil
	}
	release = strings.SplitN(release, "\n", 2)[0]
	release = path.Base(strings.ReplaceAll(release, "\\", "/"))
	if want.IMDB == "" || !validIMDB.MatchString(want.IMDB) || want.Year <= 0 {
		return fmt.Errorf("identity: expected IMDb and year are required")
	}
	ids := imdbMarker.FindAllString(release, -1)
	if candidateIMDB != "" {
		ids = append(ids, candidateIMDB)
	}
	for _, id := range ids {
		if !strings.EqualFold(id, want.IMDB) {
			return fmt.Errorf("identity: IMDb mismatch")
		}
	}
	// Try every year token so titles such as 1917 (2019) remain distinguishable.
	for _, loc := range yearMarker.FindAllStringSubmatchIndex(release, -1) {
		if (loc[2] > 0 && release[loc[2]-1] >= '0' && release[loc[2]-1] <= '9') || (loc[3] < len(release) && release[loc[3]] >= '0' && release[loc[3]] <= '9') {
			continue
		}
		y, _ := strconv.Atoi(release[loc[2]:loc[3]])
		if y != want.Year {
			continue
		}
		prefix := normalized(release[:loc[2]])
		for _, title := range want.Titles {
			if prefix != "" && prefix == normalized(title) {
				if want.TV {
					return matchEpisode(release, want)
				}
				return nil
			}
		}
	}

	return fmt.Errorf("identity: title/year mismatch or missing")
}

func matchEpisode(release string, want Identity) error {
	loc := episodeMarker.FindStringIndex(release)
	if loc != nil && want.Episode > 0 && multiEpisodeSuffix.MatchString(release[loc[1]:]) {
		return fmt.Errorf("identity: multiple episodes in a single-episode release")
	}
	m := episodeMarker.FindStringSubmatch(release)
	if m == nil {
		return fmt.Errorf("identity: missing season/episode")
	}
	sn, _ := strconv.Atoi(m[1])
	ep, _ := strconv.Atoi(m[2])
	if want.Season > 0 && sn != want.Season {
		return fmt.Errorf("identity: season mismatch")
	}
	if want.Episode > 0 && ep != want.Episode {
		return fmt.Errorf("identity: episode mismatch")
	}
	return nil
}

func (c Config) CheckPaths(paths []string) error {
	if !c.SuspiciousFiles {
		return nil
	}
	for _, p := range paths {
		p = strings.ReplaceAll(p, "\\", "/")
		if strings.HasPrefix(p, "/") || strings.Contains(p, ":") || strings.ContainsRune(p, 0) {
			return fmt.Errorf("suspicious_file: unsafe path %q", p)
		}
		for _, part := range strings.Split(p, "/") {
			if part == ".." {
				return fmt.Errorf("suspicious_file: traversal %q", p)
			}
		}
		for _, r := range p {
			if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
				return fmt.Errorf("suspicious_file: hidden control character")
			}
		}
		// Check every suffix to catch executable files disguised as videos (and vice versa).
		for _, component := range strings.Split(p, "/") {
			for _, part := range strings.Split(strings.ToLower(component), ".")[1:] {
				switch strings.TrimSpace(part) {
				case "exe", "com", "scr", "msi", "msp", "bat", "cmd", "ps1", "vbs", "vbe", "js", "jse", "wsf", "wsh", "hta", "lnk", "url", "py", "pl", "rb", "reg", "scf", "desktop", "docm", "xlsm", "sh", "bash", "app", "dmg", "pkg", "jar", "apk", "dll", "so", "dylib", "zip", "rar", "7z", "tar", "gz", "bz2", "xz", "zst", "iso", "img", "psm1":
					return fmt.Errorf("suspicious_file: blocked file %q", p)
				}
			}
		}
	}
	return nil
}

// AudioRank only interprets explicit release labels; it does not claim to inspect tracks.
func (c Config) AudioRank(title string) int {
	if c.AudioPreference != "standard" && c.AudioPreference != "descriptive" {
		return 0
	}
	if !descriptiveMarker.MatchString(title) {
		return 0
	}
	switch c.AudioPreference {
	case "standard":
		return -1
	case "descriptive":
		return 1
	}
	return 0
}

func Released(date string, now time.Time) bool {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return false
	}
	today := now.UTC().Format("2006-01-02")
	return d.Format("2006-01-02") <= today
}

# Optional media protection

`media_protection` adds admission checks to movie and TV syncs, the movie watchlist,
MCP searches, and video additions through the Library API. All checks are off when
omitted. It adds no service, dependency, download manager, endpoint, scanner, or
background polling loop. Existing libraries are not retroactively scanned.

Configure the block through the existing configuration API (or the initial
`config.json` before its first import into the configuration database). Restart
Tiramisu after changing it so sync, search, and library additions share the same
profile. The current Control Panel has no dedicated editor for this block.

## Example opt-in profile

These sizes are examples, not new defaults. Units are GiB (1,073,741,824 bytes),
despite the established `_gb` naming convention.

```json
{
  "media_protection": {
    "strict_identity": true,
    "suspicious_files": true,
    "availability": "digital_physical",
    "release_region": "US",
    "audio_preference": "standard",
    "movie_size": {"min_gb": 4, "max_gb": 60},
    "episode_size": {"min_gb": 0.25, "max_gb": 12},
    "season_pack_size": {"min_gb": 2, "max_gb": 150},
    "queue": {"mode": "audit", "failures": 3, "min_span_hours": 24}
  }
}
```

Every setting is independent. Invalid modes, negative sizes, reversed bounds and
invalid country-code shapes are rejected by configuration loading and patching.
An explicit zero minimum removes the lower size bound; zero maximum is unlimited.
Use `null` for a size profile to restore the existing behavior.

## Identity and availability

`strict_identity` verifies the requested movie against the TMDB record for its
IMDb ID, then requires an exact normalized title and year in the release name and
selected video filename. TV search verifies that the requested IMDb and TMDB IDs
agree and uses the known show titles. TV files must also carry the expected season
and episode. Library API TV adds verify their requested show against TMDB.

Punctuation, separators, case and accents are normalized; title prefixes and sequel
suffixes do not match. Movie canonical/original names and TV search's known aliases
are accepted. Any IMDb ID explicitly returned by Prowlarr or embedded in a release
or selected filename must agree. A query sent using an IMDb ID is not treated as
independent proof of the result's identity. Most releases do not carry an IMDb ID;
absence does not count as a match or a conflict. Names and metadata can be forged:
this is not a content fingerprint or a guarantee of the video's identity.

Strict mode deliberately rejects missing years (including TV names without the
premiere year), ambiguous/obfuscated filenames, and unrecognized localized titles.
It can reduce the number of usable results. Raw Library API requests must include
an IMDb ID and a year (or the existing date field); TV requires season/episode
information. Existing MCP search-based TV additions now propagate the show's IMDb
ID. Explicit TV adds must supply it themselves.

`availability` accepts:

- `off` or omitted: preserve existing availability behavior.
- `released`: require a known movie release date no later than today in UTC.
- `digital_physical`: additionally require a past digital or physical release date
  from TMDB. A theatrical date or a watch-provider listing is not sufficient.

`release_region` limits movie release dates to one uppercase country code; empty
means any region. TMDB's [release dates](https://developer.themoviedb.org/reference/movie-release-dates)
use types 4 and 5 for digital and physical releases. Both enabled modes check TV
**episode** air dates, not just a show's premiere. Every selected episode is checked
before a pack creates its first stub. Unknown/future dates, failed lookups, and
unresolvable identities refuse additions; a failed lookup is not proof a release
is dead. This relies on TMDB's date accuracy and does not establish access rights.

## Suspicious files and size limits

`suspicious_files` screens the entire metadata file list, including non-video
attachments, before creating stubs. It rejects traversal/absolute paths, hidden
control characters, executable/script/shortcut suffixes, application directories,
and common archives/disk images. Double extensions are checked. Nothing is opened,
extracted or executed. This is a filename-based risk filter, **not antivirus**; it
cannot detect malicious bytes hidden inside an ordinary video or identify every
possible executable format.

Movie and episode limits apply independently to actual selected video files. The
pack limit applies to the sum of all torrent file lengths, including attachments;
a multi-season torrent is one pack for this limit. No assumed episode count or
average is used. A TV pack's individual exposed episodes must satisfy the episode
limits too. The sync can skip undersized/oversized episode files while the Library
API rejects a requested pack if a selected episode fails its limits.

Prowlarr's listing size is the whole torrent; Torrentio's is the selected file. The
latter is never mistaken for a full pack total. Unknown listing sizes defer to
metadata; unknown/nonpositive actual sizes fail an enabled size profile.

When `movie_size` is absent, the existing resolution-specific movie limits in
`quality_scoring.movies` remain in effect. An explicit `movie_size` replaces those
legacy gates for sync and also applies to Library API additions. The episode and
pack profiles are independent of movie settings. An absent episode profile keeps
the legacy runtime-aware TV sync minimum and existing pack-file maximum; an absent
pack profile adds no total-size gate.

## Queue maintenance without new deletion defaults

Tiramisu streams on demand; it does not have a conventional download queue. This
setting controls its existing movie/TV dead-release reaper, using the persistent
metadata/zero-peer timeout counters already recorded by the engine.

| `queue` value | Behavior |
| --- | --- |
| Omitted or `null` | Preserve the existing reaper, including its legacy pruning behavior. |
| `{}` or `{"mode":"audit"}` | Log releases above the threshold; do not mark, replace or remove them through the reaper. |
| `{"mode":"off"}` | Disable dead-release marking/reaping. |
| `{"mode":"replace"}` | Re-search dead releases; keep every unreplaced stub. Replace only after a new stub exists. Movie replacements must meet or exceed the old quality score. |

Zero/omitted thresholds mean the existing three failures spanning at least 24
hours. Failures in one brief burst do not qualify. New explicit queue settings
never delete a dead stub just because no replacement was found. Existing ordinary
sync additions/upgrades and the separately configured orphan collector are outside
this switch; audit is not a dry run of the entire application. Music maintenance
is unchanged.

Rejection reasons and audit decisions appear in the existing logs with a
`[Protection]` prefix. Movie metadata rejections use the existing 12-hour hash
negative cache. The existing release blacklist remains authoritative. This change
does not introduce a permanent rejection database or blacklist a whole title.
Unused rejected candidates go through the existing reference-checked release
handler; other video/audio references keep their shared torrent alive.

## Audio preference

`audio_preference` is `off`/omitted, `standard`, or `descriptive`. It orders otherwise
eligible candidates using explicit labels such as “Audio Description”, “descriptive
audio”, and “visually impaired”, before the existing quality sort. It is a preference,
not a hard exclusion. Bare `AD` is intentionally ignored (for example, *Ad Astra*).

Unmarked releases have unknown track contents. A labeled release may contain both
standard and descriptive tracks. Tiramisu does not inspect, remove, remux, or choose
embedded tracks; playback-track selection remains with Plex/Jellyfin. No FFprobe
integration is added.

## Scope and verification

The policy covers new video admissions through sync/search/Library API, not raw
engine torrent primitives, existing stubs, audio projections or a library mirrored
from a trusted Friends master. It cannot certify media content. It makes TMDB
requests only when strict identity or availability is enabled and never reads
media bytes. Pack episode-date checks reuse one result per season within the add.

Tests use local mock catalog/indexer servers, synthetic torrent metadata, temporary
stubs and SQLite databases. No live NAS, tracker or media account is required.

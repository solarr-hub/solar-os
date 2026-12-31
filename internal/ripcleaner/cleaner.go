package ripcleaner

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ParsedRip holds deterministic metadata extracted from a locally ripped DVD/Blu-ray filename.
type ParsedRip struct {
	OriginalName    string  `json:"original_name"`
	CleanTitle      string  `json:"clean_title"`
	Year            int     `json:"year,omitempty"`
	IsTV            bool    `json:"is_tv"`
	Season          int     `json:"season,omitempty"`
	Episode         int     `json:"episode,omitempty"`
	Resolution      string  `json:"resolution,omitempty"`
	ProposedPath    string  `json:"proposed_path"`
	Confidence      float64 `json:"confidence"`
	RequiresApprove bool    `json:"requires_approval"`
}

var (
	reTV       = regexp.MustCompile(`(?i)\bS(\d{1,2})E(\d{1,2})\b`)
	reYear     = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	reRes      = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p|4K)\b`)
	reBrackets = regexp.MustCompile(`\[[^\]]*\]|\([^)]*(?:AMZN|NF|DSNP|HMAX|WEB|RIP|x264|x265|HEVC)[^)]*\)`)
	reJunk     = regexp.MustCompile(`(?i)\b(AMZN|AMAZON|NF|NETFLIX|DSNP|HMAX|ATVP|WEB[-_. ]?DL|WEBRIP|BLURAY|BLU[-_. ]?RAY|BDRIP|DVDRIP|REMUX|HDR10\+?|DV|ATMOS|DDP5\.?1|DD5\.?1|AAC2\.?0|DTS[-_. ]?HD|MA|TRUEHD|X264|H\.?264|X265|H\.?265|HEVC|10BIT|PROPER|REPACK|INTERNAL|LIMITED|UNRATED|EXTENDED|YIFY|YTS|RARBG|SPARKS|FGT|NTB|FLUX|KOGI|NTG|EVO)\b`)
	reGroupEnd = regexp.MustCompile(`-[A-Za-z0-9]{2,14}$`)
	reMultiSp  = regexp.MustCompile(`\s+`)
)

// CleanFilename deterministically removes stray Amazon/streaming tags, release groups, and codec noise
// from locally ripped DVDs/Blu-rays and outputs a Jellyfin-ready path.
func CleanFilename(filename, probedRes string) ParsedRip {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" {
		ext = ".mkv"
	}
	base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))

	res := probedRes
	if res == "" {
		if m := reRes.FindStringSubmatch(base); len(m) > 1 {
			res = strings.ToLower(m[1])
			if res == "4k" {
				res = "2160p"
			}
		}
	}

	var isTV bool
	var season, episode int
	if m := reTV.FindStringSubmatch(base); len(m) == 3 {
		isTV = true
		season, _ = strconv.Atoi(m[1])
		episode, _ = strconv.Atoi(m[2])
		base = base[:strings.Index(strings.ToLower(base), strings.ToLower(m[0]))]
	}

	var year int
	if m := reYear.FindStringSubmatch(base); len(m) == 2 {
		year, _ = strconv.Atoi(m[1])
		idx := strings.Index(base, m[1])
		if idx > 0 {
			base = base[:idx]
		}
	}

	base = reBrackets.ReplaceAllString(base, " ")
	base = reGroupEnd.ReplaceAllString(base, "")
	base = strings.NewReplacer(".", " ", "_", " ").Replace(base)
	base = reRes.ReplaceAllString(base, " ")
	base = reJunk.ReplaceAllString(base, " ")
	base = strings.Trim(base, " -_([")
	cleanTitle := strings.TrimSpace(reMultiSp.ReplaceAllString(base, " "))

	conf := 0.97
	if cleanTitle == "" {
		cleanTitle = "Unknown Rip"
		conf = 0.25
	} else if !isTV && year == 0 {
		conf = 0.80 // hold for 1-click user confirmation when movie year is missing
	}

	resTag := ""
	if res != "" {
		resTag = fmt.Sprintf(" [%s]", res)
	}

	var proposed string
	if isTV {
		proposed = fmt.Sprintf("/data/media/tv/%s/Season %02d/%s - S%02dE%02d%s%s",
			cleanTitle, season, cleanTitle, season, episode, resTag, ext)
	} else if year > 0 {
		proposed = fmt.Sprintf("/data/media/movies/%s (%d)/%s (%d)%s%s",
			cleanTitle, year, cleanTitle, year, resTag, ext)
	} else {
		proposed = fmt.Sprintf("/data/media/movies/%s/%s%s%s",
			cleanTitle, cleanTitle, resTag, ext)
	}

	return ParsedRip{
		OriginalName:    filename,
		CleanTitle:      cleanTitle,
		Year:            year,
		IsTV:            isTV,
		Season:          season,
		Episode:         episode,
		Resolution:      res,
		ProposedPath:    proposed,
		Confidence:      conf,
		RequiresApprove: conf < 0.95,
	}
}

// BuildMKVScrubArgs returns mkvpropedit arguments that remove polluted store/group title metadata
// while preserving chapters, audio tracks, and subtitles intact.
func BuildMKVScrubArgs(filePath, cleanTitle string) []string {
	return []string{filePath, "--edit", "info", "--set", "title=" + cleanTitle}
}

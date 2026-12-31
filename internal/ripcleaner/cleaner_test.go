package ripcleaner

import "testing"

func TestCleanPollutedDVDRipFilenames(t *testing.T) {
	movie := CleanFilename("The.Matrix.1999.AMZN.1080p.BluRay.x265.DDP5.1-FLUX.mkv", "")
	if movie.CleanTitle != "The Matrix" || movie.Year != 1999 || movie.Resolution != "1080p" {
		t.Fatalf("unexpected movie parse: %+v", movie)
	}
	if movie.ProposedPath != "/data/media/movies/The Matrix (1999)/The Matrix (1999) [1080p].mkv" {
		t.Fatalf("unexpected movie path: %s", movie.ProposedPath)
	}
	if movie.RequiresApprove {
		t.Fatalf("high-confidence movie with year should auto-approve")
	}

	tv := CleanFilename("Breaking.Bad.S02E09.AMZN.WEB-DL.1080p.H264-NTb.mkv", "")
	if !tv.IsTV || tv.CleanTitle != "Breaking Bad" || tv.Season != 2 || tv.Episode != 9 {
		t.Fatalf("unexpected TV parse: %+v", tv)
	}
	if tv.ProposedPath != "/data/media/tv/Breaking Bad/Season 02/Breaking Bad - S02E09 [1080p].mkv" {
		t.Fatalf("unexpected TV path: %s", tv.ProposedPath)
	}

	ambiguous := CleanFilename("HOME_MOVIE_DISC1.mkv", "1080p")
	if !ambiguous.RequiresApprove {
		t.Fatalf("rip without year should pause in approval queue: %+v", ambiguous)
	}
}

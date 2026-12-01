package medianame

import (
	"testing"

	"github.com/moistari/rls"
)

func TestParse_ExtractsTitleAndYearFromMovieFileName(t *testing.T) {
	valeurAttendue := Info{Title: "Film", Year: 1999}
	valeurObtenue := Parse("/home/u/media/Film (1999)/Film.1999.1080p.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ExtractsSeasonAndEpisodeFromEpisodeFileName(t *testing.T) {
	valeurAttendue := Info{Title: "Show", Season: 2, Episode: 3}
	valeurObtenue := Parse("/home/u/media/Show/Season 2/Show.S02E03.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_FallsBackToParentFolderWhenFileNameHasNoTitle(t *testing.T) {
	valeurAttendue := Info{Title: "Film", Year: 1999}
	valeurObtenue := Parse("/home/u/media/Film (1999)/video.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ReturnsEmptyInfoWhenNothingUsable(t *testing.T) {
	valeurAttendue := Info{}
	valeurObtenue := Parse("/home/u/media/x/.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ReadsSeasonAndEpisodeWithoutExtension(t *testing.T) {
	valeurAttendue := Info{Title: "Show", Season: 2, Episode: 3}
	valeurObtenue := Parse("/home/u/media/Show/Show.S02E03")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_TakesTitleAndYearFromFolderWhenFileHasOnlyEpisode(t *testing.T) {
	valeurAttendue := Info{Title: "Show", Year: 2010, Season: 2, Episode: 3}
	valeurObtenue := Parse("/home/u/media/Show (2010)/S02E03.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_SkipsSeasonFolderToFindTitle(t *testing.T) {
	valeurAttendue := Info{Title: "Show", Season: 2, Episode: 3}
	valeurObtenue := Parse("/home/u/media/Show/Season 02/S02E03.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_TakesTitleFromFolderWithoutYear(t *testing.T) {
	valeurAttendue := Info{Title: "Movie Name"}
	valeurObtenue := Parse("/home/u/media/Movie Name/video.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ParsesSftpStoredPath(t *testing.T) {
	valeurAttendue := Info{Title: "Film", Year: 1999}
	valeurObtenue := Parse("sftp://host/root/Film (1999)/video.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_FileYearWinsOverFolderYear(t *testing.T) {
	valeurAttendue := Info{Title: "Film", Year: 2001}
	valeurObtenue := Parse("/home/u/media/Film (1999)/Film.2001.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_FileTitleWinsOverFolderTitle(t *testing.T) {
	valeurAttendue := Info{Title: "Some Other Film"}
	valeurObtenue := Parse("/home/u/media/Collection (2010)/Some Other Film.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_KeepsEpisodeNameAsTitleInsteadOfShowFolder(t *testing.T) {
	valeurAttendue := Info{Title: "Pilot"}
	valeurObtenue := Parse("/home/u/media/Show (2010)/Pilot.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ReturnsEmptyTitleForRootLevelSeasonFolder(t *testing.T) {
	valeurAttendue := Info{Season: 1, Episode: 1}
	valeurObtenue := Parse("/Season 1/S01E01.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

func TestParse_ReturnsEmptyInfoWhenTheReleaseParserPanics(t *testing.T) {
	original := parseRelease
	parseRelease = func(string) rls.Release { panic("nom hostile") }
	t.Cleanup(func() { parseRelease = original })

	valeurAttendue := Info{}
	valeurObtenue := Parse("/home/u/media/Film (1999)/Film.1999.1080p.mkv")
	if valeurObtenue != valeurAttendue {
		t.Fatalf("attendu %+v, obtenu %+v", valeurAttendue, valeurObtenue)
	}
}

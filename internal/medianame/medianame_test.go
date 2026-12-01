package medianame

import "testing"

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

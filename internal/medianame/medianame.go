package medianame

import (
	"path"
	"regexp"
	"strings"

	"github.com/moistari/rls"
)

type Info struct {
	Title   string
	Year    int
	Season  int
	Episode int
}

var (
	seasonFolderPattern = regexp.MustCompile(`(?i)^(season|saison|s)[ ._-]*\d+$`)
	videoExtensions     = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".ts": true, ".wmv": true, ".mov": true, ".m2ts": true, ".webm": true, ".mpg": true, ".mpeg": true, ".flv": true, ".iso": true}
	genericStems        = map[string]bool{"video": true, "movie": true, "film": true}
)

func Parse(filePath string) Info {
	stem := stemWithoutVideoExtension(path.Base(filePath))
	if stem == "" {
		return Info{}
	}
	fileInfo := parseName(stem)
	folderInfo := parseName(titleFolderName(path.Dir(filePath)))
	if folderInfo.Title == "" || fileNameCarriesTitle(fileInfo) {
		return fileInfo
	}
	fileInfo.Title = folderInfo.Title
	if fileInfo.Year == 0 {
		fileInfo.Year = folderInfo.Year
	}
	return fileInfo
}

func fileNameCarriesTitle(fileInfo Info) bool {
	return fileInfo.Title != "" && !genericStems[strings.ToLower(fileInfo.Title)]
}

func stemWithoutVideoExtension(fileName string) string {
	extension := path.Ext(fileName)
	if videoExtensions[strings.ToLower(extension)] {
		return strings.TrimSuffix(fileName, extension)
	}
	return fileName
}

func titleFolderName(directory string) string {
	folderName := path.Base(directory)
	if seasonFolderPattern.MatchString(folderName) {
		folderName = path.Base(path.Dir(directory))
	}
	if folderName == "/" || folderName == "." {
		return ""
	}
	return folderName
}

var parseRelease = rls.ParseString

func parseName(name string) (info Info) {
	// La bibliothèque rls peut paniquer sur un nom hostile : le nom devient inconnu, le scan continue.
	defer func() {
		if recover() != nil {
			info = Info{}
		}
	}()
	release := parseRelease(name)
	return Info{
		Title:   strings.TrimSpace(release.Title),
		Year:    release.Year,
		Season:  release.Series,
		Episode: release.Episode,
	}
}

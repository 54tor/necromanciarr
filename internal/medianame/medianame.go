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
	videoExtensions     = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".ts": true, ".wmv": true, ".mov": true}
	genericStems        = map[string]bool{"video": true, "movie": true, "film": true}
)

func Parse(filePath string) Info {
	stem := stemWithoutVideoExtension(path.Base(filePath))
	if stem == "" {
		return Info{}
	}
	fileInfo := parseName(stem)
	folderInfo := parseName(titleFolderName(path.Dir(filePath)))
	if folderInfo.Title == "" || fileNameCarriesTitle(fileInfo, folderInfo) {
		return fileInfo
	}
	fileInfo.Title = folderInfo.Title
	if fileInfo.Year == 0 {
		fileInfo.Year = folderInfo.Year
	}
	return fileInfo
}

func fileNameCarriesTitle(fileInfo, folderInfo Info) bool {
	hasUsableTitle := fileInfo.Title != "" && !genericStems[strings.ToLower(fileInfo.Title)]
	hasIdentity := fileInfo.Year != 0 || fileInfo.Season != 0 || fileInfo.Episode != 0
	return hasUsableTitle && (hasIdentity || folderInfo.Year == 0)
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
		return path.Base(path.Dir(directory))
	}
	return folderName
}

func parseName(name string) Info {
	release := rls.ParseString(name)
	return Info{
		Title:   strings.TrimSpace(release.Title),
		Year:    release.Year,
		Season:  release.Series,
		Episode: release.Episode,
	}
}

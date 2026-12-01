package medianame

import (
	"path/filepath"
	"strings"

	"github.com/moistari/rls"
)

type Info struct {
	Title   string
	Year    int
	Season  int
	Episode int
}

func Parse(path string) Info {
	fileName := filepath.Base(path)
	stem := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	if stem == "" {
		return Info{}
	}
	fileInfo := parseName(stem)
	if hasIdentity(fileInfo) {
		return fileInfo
	}
	folderInfo := parseName(filepath.Base(filepath.Dir(path)))
	if folderInfo.Year != 0 {
		return folderInfo
	}
	return fileInfo
}

func hasIdentity(info Info) bool {
	return info.Year != 0 || info.Season != 0 || info.Episode != 0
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

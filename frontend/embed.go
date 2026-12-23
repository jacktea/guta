package frontend

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var rawDist embed.FS

//go:embed all:dist-site
var rawSiteDist embed.FS

// DistFS returns the built Vite frontend assets rooted at dist/.
func DistFS() fs.FS {
	sub, err := fs.Sub(rawDist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// SiteDistFS returns the built slim read-only static site SPA rooted at dist-site/.
func SiteDistFS() fs.FS {
	sub, err := fs.Sub(rawSiteDist, "dist-site")
	if err != nil {
		panic(err)
	}
	return sub
}

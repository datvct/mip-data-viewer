// The crawl viewer embeds its browser assets into one executable.
package main

import (
	"embed"
	"io/fs"
	"log"

	"crawlviewer/internal/server"
)

//go:embed static
var assets embed.FS

func main() {
	web, err := fs.Sub(assets, "static")
	if err != nil {
		log.Fatal(err)
	}
	server.Run(web)
}

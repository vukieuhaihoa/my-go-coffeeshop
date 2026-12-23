// Package ui holds the files of the shop page: HTML, CSS, JavaScript, images and sounds.
// They come from github.com/thangchung/go-coffeeshop, under the MIT license in the LICENSE file next to this one.
package ui

import "embed"

// Files are the page's files, built into the binary.
// index.html sits at the root, and everything it loads sits under static/.
//
//go:embed index.html static
var Files embed.FS

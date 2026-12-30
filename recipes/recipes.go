// Package recipes holds the Tabib recipes that come with Hearth
// (docs/specs/hissa-tabib.md 5.7). Each file is one recipe, named after
// its id; internal/helper/fixd/fix reads and checks them. The rules for
// writing one are in README.md.
package recipes

import "embed"

// FS has every <id>.json.
//
//go:embed *.json
var FS embed.FS

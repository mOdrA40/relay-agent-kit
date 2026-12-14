// Package migrations bundles the forward SQL migrations with relay-admin.
package migrations

import "embed"

//go:embed *.sql
var files embed.FS

func Files() embed.FS { return files }

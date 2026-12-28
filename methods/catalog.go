package methods

import (
	_ "embed"
	"io"
)

//go:embed catalog.json
var catalog []byte

func PrintCatalog(w io.Writer) error {
	_, err := w.Write(catalog)
	return err
}

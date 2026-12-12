package protocol

import (
	"encoding/json"
	"io"
)

// WriteJSON writes doc as one JSON document with a two-space indent and without HTML escapes.
// CONTRACT: each JSON document that sfy publishes has its own struct, so doc is any.
func WriteJSON(w io.Writer, doc any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

package api

import (
	"archive/zip"
	"bytes"
)

func newZipWriter(buf *bytes.Buffer) *zip.Writer { return zip.NewWriter(buf) }

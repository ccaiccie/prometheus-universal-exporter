package config

import (
	"fmt"
	"path"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// checkFileDecoders refuses a collector of a type that reads files, with
// decoder.type auto, whose request.path, or a request.files pattern, ends in
// an extension that picks a decoder its transform cannot read: every read of
// such a file would fail, as with that decoder.type written out
// (transform.CheckDecoder). A probe's path parameter is checked when it
// comes, and a static target's request.path by checkTargetFileDecoder.
func checkFileDecoders(x *model.Collector) error {
	if x.Decoder.Type != "auto" || !requestTypeOf(x).FileExtensions {
		return nil
	}
	if len(x.Request.Files) > 0 {
		for _, pattern := range x.Request.Files {
			if err := checkFileDecoder(x, pattern, true, fmt.Sprintf("its request.files pattern %q", pattern)); err != nil {
				return err
			}
		}
		return nil
	}
	return checkFileDecoder(x, x.Request.Path, false, fmt.Sprintf("its request.path %q", x.Request.Path))
}

// checkTargetFileDecoder is checkFileDecoders for the request.path a static
// target reads in place of its collector's.
func checkTargetFileDecoder(t *model.StaticTarget, x *model.Collector) error {
	if !t.Request.PathSet || x.Decoder.Type != "auto" || !requestTypeOf(x).FileExtensions {
		return nil
	}
	return checkFileDecoder(x, t.Request.Path, false, fmt.Sprintf("target %q request.path %q", t.Name, t.Request.Path))
}

func checkFileDecoder(x *model.Collector, name string, pattern bool, where string) error {
	decoder := fixedExtensionDecoder(name, pattern)
	if decoder == "" {
		return nil
	}
	return transform.CheckAutoDecoder(x, decoder, "the extension of "+where, true)
}

// fixedExtensionDecoder is the decoder the extension of name picks
// (fetch.LocalFileContentType) when every file name can stand for has that
// extension, and "" otherwise: when the extension picks none, or a
// placeholder or, in a request.files pattern, a glob character after the
// last dot can change it. A placeholder before that dot cannot, whatever
// it is filled with.
func fixedExtensionDecoder(name string, pattern bool) string {
	ext := path.Ext(path.Base(name))
	special := "{}"
	if pattern {
		special += `*?[]\`
	}
	if ext == "" || strings.ContainsAny(ext, special) {
		return ""
	}
	return decode.ContentTypeDecoder(fetch.LocalFileContentType(ext))
}

package main

import (
	"slices"
	"strings"

	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// A questionnaire PDF is posted in the approval thread as uploaded, and a
// template is handed to every requester, so either could carry something
// that runs when a person opens it in a PDF reader. Request Hub never runs
// anything in a PDF itself, but it refuses one that carries active content:
// scripts (including Acrobat's field format scripts), actions that launch
// programs, open other files or send the form somewhere, and attached
// files. Going to a page or opening a web link is not active content.

// activeContentError lists what active content a PDF carries.
type activeContentError struct {
	kinds []string
}

func (e *activeContentError) Error() string {
	return "pdf: active content: " + strings.Join(e.kinds, ", ")
}

// Active content kinds, as the messages name them.
const (
	activeScripts     = "scripts"
	activeActions     = "actions that open programs, files or web forms"
	activeAttachments = "attached files"
	activeMedia       = "embedded media"
)

// activeActionTypes are the action types (/S) that run code, open a
// program or another file, or send or load the form's data.
var activeActionTypes = map[types.Name]string{
	"JavaScript":       activeScripts,
	"Launch":           activeActions,
	"GoToR":            activeActions,
	"GoToE":            activeActions,
	"SubmitForm":       activeActions,
	"ImportData":       activeActions,
	"Rendition":        activeMedia,
	"RichMediaExecute": activeMedia,
}

// activeAnnotTypes are the annotation types (/Subtype) that carry a file
// or media.
var activeAnnotTypes = map[types.Name]string{
	"FileAttachment": activeAttachments,
	"RichMedia":      activeMedia,
	"Screen":         activeMedia,
	"Movie":          activeMedia,
	"Sound":          activeMedia,
}

// maxActiveScanDepth bounds how deep scanActive follows direct objects
// nested in one object; pdfcpu's own recursion limit is lower.
const maxActiveScanDepth = 64

// findActiveContent checks every object pdfcpu read from the PDF, so
// nothing hides behind an unusual place in the document: actions can sit in
// the catalog, on pages, on annotations, on fields and in name trees.
func findActiveContent(x *pdfmodel.XRefTable) error {
	found := map[string]bool{}
	for _, entry := range x.Table {
		if entry == nil || entry.Free || entry.Object == nil {
			continue
		}
		scanActive(entry.Object, found, 0)
	}
	if len(found) == 0 {
		return nil
	}
	var kinds []string
	for _, k := range []string{activeScripts, activeActions, activeAttachments, activeMedia} {
		if found[k] {
			kinds = append(kinds, k)
		}
	}
	return &activeContentError{kinds: kinds}
}

func scanActive(o types.Object, found map[string]bool, depth int) {
	if depth > maxActiveScanDepth {
		return
	}
	var d types.Dict
	switch v := o.(type) {
	case types.Dict:
		d = v
	case types.StreamDict:
		d = v.Dict
	case *types.StreamDict:
		d = v.Dict
	case types.Array:
		for _, e := range v {
			scanActive(e, found, depth+1)
		}
		return
	default:
		return
	}
	if _, ok := d["JS"]; ok {
		found[activeScripts] = true
	}
	if s, ok := d["S"].(types.Name); ok {
		if k, ok := activeActionTypes[s]; ok {
			found[k] = true
		}
	}
	if st, ok := d["Subtype"].(types.Name); ok {
		if k, ok := activeAnnotTypes[st]; ok {
			found[k] = true
		}
	}
	if t, ok := d["Type"].(types.Name); ok && t == "EmbeddedFile" {
		found[activeAttachments] = true
	}
	for _, key := range []string{"EF", "EmbeddedFiles"} {
		if _, ok := d[key]; ok {
			found[activeAttachments] = true
		}
	}
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		scanActive(d[k], found, depth+1)
	}
}

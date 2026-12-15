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
// programs, open other files or web links (phishing lure), send the form
// somewhere, and attached files. Going to a page inside the same PDF is
// still allowed.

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
	activeActions     = "actions that open programs, files, web links or web forms"
	activeAttachments = "attached files"
	activeMedia       = "embedded media"
	// activeUnresolved is an action or annotation whose type points at an
	// object that isn't there, so it can't be checked.
	activeUnresolved = "entries whose type can't be read"
)

// activeActionTypes are the action types (/S) that run code, open a
// program, another file or a web URL, or send or load the form's data.
// URI is refused so an OpenAction or Link cannot auto-navigate approvers
// to an attacker site when they open the PDF.
var activeActionTypes = map[types.Name]string{
	"JavaScript":       activeScripts,
	"Launch":           activeActions,
	"URI":              activeActions,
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
		scanActive(x, entry.Object, found, 0)
	}
	if len(found) == 0 {
		return nil
	}
	var kinds []string
	for _, k := range []string{activeScripts, activeActions, activeAttachments, activeMedia, activeUnresolved} {
		if found[k] {
			kinds = append(kinds, k)
		}
	}
	return &activeContentError{kinds: kinds}
}

// typeName reads a dictionary's /S, /Subtype or /Type entry. A PDF may store
// the name as a separate object, which a reader follows, so the scan follows
// it too. ok is false when the entry is a reference that doesn't lead to a
// name.
func typeName(x *pdfmodel.XRefTable, d types.Dict, key string) (n types.Name, present, ok bool) {
	o, present := d[key]
	if !present {
		return "", false, true
	}
	for range maxFieldDepth {
		switch v := o.(type) {
		case types.Name:
			return v, true, true
		case types.IndirectRef:
			next, err := x.Dereference(v)
			if err != nil || next == nil {
				return "", true, false
			}
			o = next
		default:
			// Not a name: nothing a reader would act on.
			return "", true, true
		}
	}
	return "", true, false
}

func scanActive(x *pdfmodel.XRefTable, o types.Object, found map[string]bool, depth int) {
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
			scanActive(x, e, found, depth+1)
		}
		return
	default:
		return
	}
	if _, ok := d["JS"]; ok {
		found[activeScripts] = true
	}
	classify := func(key string, kinds map[types.Name]string) types.Name {
		n, present, ok := typeName(x, d, key)
		if present && !ok {
			found[activeUnresolved] = true
		}
		if k, hit := kinds[n]; hit {
			found[k] = true
		}
		return n
	}
	classify("S", activeActionTypes)
	classify("Subtype", activeAnnotTypes)
	if classify("Type", nil) == "EmbeddedFile" {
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
		scanActive(x, d[k], found, depth+1)
	}
}

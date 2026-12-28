// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"embed"
	"encoding/json"
	"html/template"
	"strings"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/source"
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.New("").ParseFS(templateFS, "templates/*.html"))

// page is what every page shows around its content.
type page struct {
	Title     string
	PageTitle string
	Generator string
	Root      string
	Namespace string
	Issuer    string
	Identity  string
	Verified  bool
}

type listPage struct {
	page
	Rows []listRow
}

type listRow struct {
	Name, Latest, Description, Signer string
}

type versionPage struct {
	page
	Name        string
	Version     string
	Latest      string
	Description string
	Source      string
	Digest      string
	Signer      string
	Snippet     string
	Inputs      []inputRow
	Requires    []requireRow
	Versions    []versionRow
	// Canonical marks the fragment's own page, which shows its latest
	// version; a version page is under it.
	Canonical bool
}

type inputRow struct {
	Name, Type, Default, Description string
	Required                         bool
}

type requireRow struct {
	Source, Version, Link string
}

type versionRow struct {
	Version, Digest, Signer, Link string
	Current                       bool
}

func render(name string, data any) ([]byte, error) {
	var b bytes.Buffer
	if err := templates.ExecuteTemplate(&b, name+".html", data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (o Options) page(root string) page {
	p := page{
		Title: o.Title, PageTitle: o.Title, Generator: o.Generator, Root: root,
		Namespace: o.Registry + "/" + o.Namespace,
	}
	if o.Trust != nil {
		p.Verified, p.Issuer, p.Identity = true, o.Trust.Issuer, o.Trust.Identity
	}
	return p
}

func (o Options) listPage(frags []fragment) listPage {
	lp := listPage{page: o.page("")}
	for _, f := range frags {
		latest := f.versions[0]
		lp.Rows = append(lp.Rows, listRow{
			Name: f.name, Latest: latest.Version, Description: f.entry.Description, Signer: latest.Signer,
		})
	}
	return lp
}

// versionPage is the page of f's version at i, which sits two levels
// below the root.
func (o Options) versionPage(f fragment, i int, all []fragment) versionPage {
	r := f.versions[i]
	vp := versionPage{
		page: o.page("../../"), Name: f.name, Version: r.Version, Latest: f.entry.Latest,
		Description: r.Description, Source: "oci://" + o.Registry + "/" + o.Namespace + "/" + f.name,
		Digest: r.Digest, Signer: r.Signer,
	}
	vp.PageTitle = f.name + " " + r.Version + " · " + o.Title
	if vp.Description == "" {
		vp.Description = f.entry.Description
	}
	vp.Snippet = o.snippet(f.name, r)
	for _, in := range r.Inputs {
		vp.Inputs = append(vp.Inputs, inputRow{
			Name: in.Name, Type: in.Type, Default: defaultText(in), Description: in.Description, Required: in.Required,
		})
	}
	names := map[string]bool{}
	for _, g := range all {
		names[g.name] = true
	}
	for _, req := range r.Requires {
		row := requireRow{Source: req.Source, Version: req.Version}
		if s, err := source.Parse(req.Source, "", nil); err == nil && s.Kind == source.OCI &&
			s.Registry == o.Registry && registry.Namespace(s) == o.Namespace && names[registry.Name(s)] {
			row.Link = registry.Name(s) + "/"
		}
		vp.Requires = append(vp.Requires, row)
	}
	for j, v := range f.versions {
		vp.Versions = append(vp.Versions, versionRow{
			Version: v.Version, Digest: v.Digest, Signer: v.Signer, Link: f.name + "/" + v.Version + "/", Current: j == i,
		})
	}
	return vp
}

// snippet is the stack file text that uses r: the namespace's registries:
// entry, with the trusted identity when there is one, and a use: giving
// each required input a placeholder.
func (o Options) snippet(name string, r release) string {
	var b strings.Builder
	tmpl := "oci://" + o.Registry + "/" + o.Namespace + "/" + format.NameSubstitution
	b.WriteString("registries:\n")
	if o.Trust != nil {
		b.WriteString("  " + o.Alias + ":\n")
		b.WriteString("    template: " + tmpl + "\n")
		b.WriteString("    issuer: " + o.Trust.Issuer + "\n")
		b.WriteString("    identity: " + o.Trust.Identity + "\n")
	} else {
		b.WriteString("  " + o.Alias + ": " + tmpl + "\n")
	}
	b.WriteString("use:\n")
	b.WriteString("  - source: " + o.Alias + "/" + name + "\n")
	b.WriteString("    version: \"" + caret(r.Version) + "\"\n")
	var required []registry.IndexInput
	for _, in := range r.Inputs {
		if in.Required {
			required = append(required, in)
		}
	}
	if len(required) > 0 {
		b.WriteString("    with:\n")
		for _, in := range required {
			b.WriteString("      " + in.Name + ": " + placeholder(in.Type) + " # required\n")
		}
	}
	return b.String()
}

func placeholder(typ string) string {
	switch typ {
	case format.TypeInt:
		return "0"
	case format.TypeBool:
		return "false"
	case format.TypeList:
		return "[]"
	case format.TypeMap:
		return "{}"
	default:
		return `""`
	}
}

func defaultText(in registry.IndexInput) string {
	if in.Default == nil {
		return ""
	}
	if s, ok := in.Default.(string); ok {
		return s
	}
	b, err := json.Marshal(in.Default)
	if err != nil {
		return ""
	}
	return string(b)
}

package cardigann

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
)

func decodeCharset(raw []byte, encName string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encName)) {
	case "", "utf-8", "utf8":
		return raw, nil
	case "windows-1250":
		return charmap.Windows1250.NewDecoder().Bytes(raw)
	case "windows-1251":
		return charmap.Windows1251.NewDecoder().Bytes(raw)
	case "windows-1252":
		return charmap.Windows1252.NewDecoder().Bytes(raw)
	case "windows-1255":
		return charmap.Windows1255.NewDecoder().Bytes(raw)
	case "windows-1256":
		return charmap.Windows1256.NewDecoder().Bytes(raw)
	case "windows-874", "tis-620":
		return charmap.Windows874.NewDecoder().Bytes(raw)
	case "iso-8859-1", "latin1":
		return charmap.ISO8859_1.NewDecoder().Bytes(raw)
	case "iso-8859-2", "latin2":
		return charmap.ISO8859_2.NewDecoder().Bytes(raw)
	default:
		return raw, nil
	}
}

func cleanSelector(sel string) string {
	s := strings.TrimSpace(sel)
	if strings.HasPrefix(s, ":scope") {
		s = strings.TrimSpace(strings.TrimPrefix(s, ":scope"))
		s = strings.TrimSpace(strings.TrimPrefix(s, ">"))
	}
	return s
}

func extractHTMLRows(body []byte, def *Definition, data TemplateData) ([]map[string]string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	rowSel, err := RenderTemplate(def.Search.Rows.Selector, data)
	if err != nil {
		return nil, err
	}
	selection := doc.Find(cleanSelector(rowSel))
	var rows []map[string]string
	currentDate := ""
	selection.Each(func(_ int, row *goquery.Selection) {
		if def.Search.Rows.DateHeaders != nil {
			if header, ok := extractHTMLField(row, *def.Search.Rows.DateHeaders, data); ok && header != "" {
				currentDate = header
				return
			}
		}
		if def.Search.Rows.MissingAttributeEqualsNoResults && def.Search.Rows.Attribute != "" {
			if _, exists := row.Attr(def.Search.Rows.Attribute); !exists {
				return
			}
		}
		// rows.after merges the following N sibling elements (e.g. a second detail <tr>) into the row scope.
		scope := row
		if def.Search.Rows.After > 0 {
			nodes := []*html.Node{row.Get(0)}
			next := row.Next()
			for i := 0; i < def.Search.Rows.After && next.Length() > 0; i++ {
				nodes = append(nodes, next.Get(0))
				next = next.Next()
			}
			scope = &goquery.Selection{Nodes: nodes}
		}
		rowData := data
		rowData.Result = make(map[string]string, len(def.Search.Fields)+1)
		if currentDate != "" {
			rowData.Result["date"] = currentDate
		}
		if evaluateFields(def.Search.Fields, &rowData, func(f Field, d TemplateData) (string, bool) {
			return extractHTMLField(scope, f, d)
		}) {
			rows = append(rows, rowData.Result)
		}
	})
	return rows, nil
}

func extractHTMLField(scope *goquery.Selection, field Field, data TemplateData) (string, bool) {
	target := scope
	if field.Selector != "" {
		sel, err := RenderTemplate(field.Selector, data)
		if err != nil {
			return "", false
		}
		sel = cleanSelector(sel)
		if sel != "" {
			if sel == ":root" {
				// Keep scope as-is when a selector targets the matched node itself.
			} else {
				found := scope.Find(sel)
				if found.Length() == 0 && scope.Is(sel) {
					found = scope
				}
				if found.Length() == 0 {
					return "", false
				}
				target = found.First()
			}
		}
	}
	if len(field.Case) > 0 {
		for _, kv := range field.Case {
			if kv.Key == "*" {
				val, err := RenderTemplate(kv.Value, data)
				return val, err == nil
			}
			keySel, err := RenderTemplate(kv.Key, data)
			if err != nil {
				continue
			}
			keySel = cleanSelector(keySel)
			if target.Is(keySel) || target.Find(keySel).Length() > 0 {
				val, err := RenderTemplate(kv.Value, data)
				return val, err == nil
			}
		}
		return "", false
	}
	if field.Text != "" {
		val, err := RenderTemplate(field.Text, data)
		return val, err == nil
	}
	var raw string
	if field.Attribute != "" {
		val, exists := target.Attr(field.Attribute)
		if !exists {
			return "", false
		}
		raw = val
	} else {
		raw = extractHTMLText(target, field.Remove)
	}
	return strings.TrimSpace(raw), true
}

func extractHTMLText(sel *goquery.Selection, removeSel string) string {
	if removeSel == "" {
		return sel.Text()
	}
	cloned := sel.Clone()
	cloned.Find(cleanSelector(removeSel)).Remove()
	return cloned.Text()
}

func evaluateFields(fields OrderedFields, data *TemplateData, extract func(Field, TemplateData) (string, bool)) bool {
	for _, nf := range fields {
		f := nf.Field
		var val string
		var ok bool
		if f.Selector == "" && len(f.Case) == 0 && f.Text != "" {
			rendered, err := RenderTemplate(f.Text, *data)
			if err == nil {
				val, ok = rendered, true
			}
		} else {
			val, ok = extract(f, *data)
		}
		if !ok || val == "" {
			if f.Default != "" {
				if rendered, err := RenderTemplate(f.Default, *data); err == nil {
					val, ok = rendered, true
				}
			}
		}
		if ok && len(f.Filters) > 0 {
			filtered, err := ApplyFilters(val, f.Filters, *data)
			if err != nil {
				if !f.Optional {
					return false
				}
				val = ""
			} else {
				val = filtered
			}
		}
		if !ok && !f.Optional && nf.Name == "title" {
			return false
		}
		if val != "" || ok {
			data.Result[nf.Name] = strings.TrimSpace(val)
		}
	}
	return data.Result["title"] != ""
}

func extractJSONRows(body []byte, def *Definition, data TemplateData) ([]map[string]string, error) {
	var root any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	sel, err := RenderTemplate(def.Search.Rows.Selector, data)
	if err != nil {
		return nil, err
	}
	itemsVal, ok := jsonPath(root, sel)
	if !ok {
		return nil, nil
	}
	items := toJSONSlice(itemsVal)
	var rows []map[string]string
	for _, item := range items {
		if def.Search.Rows.Attribute != "" && def.Search.Rows.Multiple {
			subVal, ok := jsonPath(item, def.Search.Rows.Attribute)
			if !ok {
				continue
			}
			for _, child := range toJSONSlice(subVal) {
				merged := mergeJSONObjects(item, child)
				if res, ok := evaluateJSONRow(merged, def, data); ok {
					rows = append(rows, res)
				}
			}
			continue
		}
		if def.Search.Rows.Attribute != "" {
			if subVal, ok := jsonPath(item, def.Search.Rows.Attribute); ok {
				item = mergeJSONObjects(item, subVal)
			} else if def.Search.Rows.MissingAttributeEqualsNoResults {
				continue
			}
		}
		if res, ok := evaluateJSONRow(item, def, data); ok {
			rows = append(rows, res)
		}
	}
	return rows, nil
}

func evaluateJSONRow(item any, def *Definition, data TemplateData) (map[string]string, bool) {
	rowData := data
	rowData.Result = make(map[string]string, len(def.Search.Fields))
	ok := evaluateFields(def.Search.Fields, &rowData, func(f Field, d TemplateData) (string, bool) {
		return extractJSONField(item, f, d)
	})
	return rowData.Result, ok
}

func extractJSONField(item any, f Field, data TemplateData) (string, bool) {
	if len(f.Case) > 0 {
		raw, _ := extractJSONValue(item, f.Selector, data)
		for _, kv := range f.Case {
			if kv.Key == "*" || kv.Key == raw {
				val, err := RenderTemplate(kv.Value, data)
				return val, err == nil
			}
		}
		return "", false
	}
	if f.Text != "" {
		val, err := RenderTemplate(f.Text, data)
		return val, err == nil
	}
	return extractJSONValue(item, f.Selector, data)
}

func extractJSONValue(item any, selector string, data TemplateData) (string, bool) {
	if selector == "" {
		return "", false
	}
	sel, err := RenderTemplate(selector, data)
	if err != nil {
		return "", false
	}
	val, ok := jsonPath(item, sel)
	if !ok || val == nil {
		return "", false
	}
	return jsonScalar(val), true
}

func jsonPath(root any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" || path == "$" || path == "." {
		return root, true
	}
	path = strings.TrimPrefix(path, "$.")
	path = strings.TrimPrefix(path, "$")
	cur := root
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			continue
		}
		// Handle key[idx] segments like files[0].
		for seg != "" {
			var key string
			var idx = -1
			if open := strings.IndexByte(seg, '['); open >= 0 {
				close := strings.IndexByte(seg[open:], ']')
				if close < 0 {
					return nil, false
				}
				key = seg[:open]
				rawIdx := seg[open+1 : open+close]
				if n, err := strconv.Atoi(rawIdx); err == nil {
					idx = n
				}
				seg = seg[open+close+1:]
			} else {
				key = seg
				seg = ""
			}
			if key != "" {
				obj, ok := cur.(map[string]any)
				if !ok {
					return nil, false
				}
				next, exists := obj[key]
				if !exists {
					return nil, false
				}
				cur = next
			}
			if idx >= 0 {
				arr, ok := cur.([]any)
				if !ok || idx >= len(arr) {
					return nil, false
				}
				cur = arr[idx]
			}
		}
	}
	return cur, true
}

func toJSONSlice(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	case map[string]any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			out = append(out, item)
		}
		return out
	default:
		return []any{x}
	}
}

func mergeJSONObjects(parent, child any) any {
	pMap, pOK := parent.(map[string]any)
	cMap, cOK := child.(map[string]any)
	if !pOK {
		return child
	}
	if !cOK {
		return parent
	}
	merged := make(map[string]any, len(pMap)+len(cMap))
	for k, v := range pMap {
		merged[k] = v
	}
	for k, v := range cMap {
		merged[k] = v
	}
	return merged
}

func jsonScalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s := jsonScalar(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprint(x)
	}
}

type xmlNode struct {
	Name     string
	Local    string
	Attrs    map[string]string
	Text     strings.Builder
	Children []*xmlNode
}

func parseXMLTree(body []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	root := &xmlNode{Name: "root", Local: "root"}
	stack := []*xmlNode{root}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if t.Name.Space != "" {
				name = t.Name.Space + ":" + t.Name.Local
			}
			node := &xmlNode{Name: name, Local: t.Name.Local, Attrs: make(map[string]string, len(t.Attr))}
			for _, a := range t.Attr {
				node.Attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
			stack = append(stack, node)
		case xml.CharData:
			stack[len(stack)-1].Text.Write(t)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return root, nil
}

func (n *xmlNode) findAll(selector string) []*xmlNode {
	parts := strings.Fields(strings.ReplaceAll(selector, ">", " "))
	if len(parts) == 0 {
		return nil
	}
	cur := []*xmlNode{n}
	for _, part := range parts {
		tag, attrName, attrVal := parseSimpleXMLSelector(part)
		var next []*xmlNode
		for _, node := range cur {
			collectXML(node, tag, attrName, attrVal, &next)
		}
		cur = next
	}
	return cur
}

func parseSimpleXMLSelector(sel string) (tag, attrName, attrVal string) {
	s := strings.TrimSpace(sel)
	if open := strings.IndexByte(s, '['); open >= 0 {
		close := strings.IndexByte(s[open:], ']')
		if close > 0 {
			inner := s[open+1 : open+close]
			if k, v, ok := strings.Cut(inner, "="); ok {
				attrName = strings.ToLower(strings.TrimSpace(k))
				attrVal = strings.Trim(strings.TrimSpace(v), `"'`)
			} else {
				attrName = strings.ToLower(strings.TrimSpace(inner))
			}
			s = s[:open]
		}
	}
	// Cardigann XML selectors escape namespace colons as `nyaa\:seeders` or `torznab\:attr`.
	s = strings.ReplaceAll(s, `\:`, ":")
	return strings.ToLower(strings.TrimSpace(s)), attrName, attrVal
}

func collectXML(node *xmlNode, tag, attrName, attrVal string, out *[]*xmlNode) {
	for _, child := range node.Children {
		if xmlMatches(child, tag, attrName, attrVal) {
			*out = append(*out, child)
		}
		collectXML(child, tag, attrName, attrVal, out)
	}
}

func xmlMatches(node *xmlNode, tag, attrName, attrVal string) bool {
	if tag != "" && tag != "*" {
		local := strings.ToLower(node.Local)
		if _, after, ok := strings.Cut(tag, ":"); ok {
			if local != after && strings.ToLower(node.Name) != tag {
				return false
			}
		} else if local != tag {
			return false
		}
	}
	if attrName != "" {
		got, ok := node.Attrs[attrName]
		if !ok {
			return false
		}
		if attrVal != "" && got != attrVal {
			return false
		}
	}
	return true
}

func extractXMLRows(body []byte, def *Definition, data TemplateData) ([]map[string]string, error) {
	root, err := parseXMLTree(body)
	if err != nil {
		return nil, err
	}
	rowSel, err := RenderTemplate(def.Search.Rows.Selector, data)
	if err != nil {
		return nil, err
	}
	nodes := root.findAll(rowSel)
	var rows []map[string]string
	for _, node := range nodes {
		rowData := data
		rowData.Result = make(map[string]string, len(def.Search.Fields))
		if evaluateFields(def.Search.Fields, &rowData, func(f Field, d TemplateData) (string, bool) {
			return extractXMLField(node, f, d)
		}) {
			rows = append(rows, rowData.Result)
		}
	}
	return rows, nil
}

func extractXMLField(node *xmlNode, f Field, data TemplateData) (string, bool) {
	target := node
	if f.Selector != "" {
		sel, err := RenderTemplate(f.Selector, data)
		if err != nil {
			return "", false
		}
		matches := node.findAll(sel)
		if len(matches) == 0 {
			return "", false
		}
		target = matches[0]
	}
	if len(f.Case) > 0 {
		raw := strings.TrimSpace(target.Text.String())
		if f.Attribute != "" {
			raw = target.Attrs[strings.ToLower(f.Attribute)]
		}
		for _, kv := range f.Case {
			if kv.Key == "*" || kv.Key == raw {
				val, err := RenderTemplate(kv.Value, data)
				return val, err == nil
			}
		}
		return "", false
	}
	if f.Text != "" {
		val, err := RenderTemplate(f.Text, data)
		return val, err == nil
	}
	if f.Attribute != "" {
		val, ok := target.Attrs[strings.ToLower(f.Attribute)]
		return strings.TrimSpace(val), ok
	}
	return strings.TrimSpace(target.Text.String()), true
}

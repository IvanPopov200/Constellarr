package cardigann

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Definition struct {
	ID             string       `yaml:"id"`
	Name           string       `yaml:"name"`
	Description    string       `yaml:"description"`
	Language       string       `yaml:"language"`
	Type           string       `yaml:"type"`
	Encoding       string       `yaml:"encoding"`
	Links          []string     `yaml:"links"`
	LegacyLinks    []string     `yaml:"legacylinks"`
	FollowRedirect bool         `yaml:"followredirect"`
	RequestDelay   float64      `yaml:"requestDelay"`
	Caps           Caps         `yaml:"caps"`
	Settings       []Setting    `yaml:"settings"`
	Login          *LoginBlock  `yaml:"login"`
	Search         SearchBlock  `yaml:"search"`
	Download       *DownloadBlk `yaml:"download"`
}

type Caps struct {
	Categories       map[string]string `yaml:"categories"`
	CategoryMappings []CategoryMapping `yaml:"categorymappings"`
	Modes            map[string][]string `yaml:"modes"`
}

type CategoryMapping struct {
	ID      string `yaml:"id"`
	Cat     string `yaml:"cat"`
	Desc    string `yaml:"desc"`
	Default bool   `yaml:"default"`
}

type Setting struct {
	Name    string      `yaml:"name"`
	Type    string      `yaml:"type"`
	Label   string      `yaml:"label"`
	Default any         `yaml:"default"`
	Options OrderedMap  `yaml:"options"`
}

type LoginBlock struct {
	Path           string            `yaml:"path"`
	SubmitPath     string            `yaml:"submitpath"`
	Method         string            `yaml:"method"`
	Form           string            `yaml:"form"`
	Inputs         OrderedMap        `yaml:"inputs"`
	SelectorInputs map[string]Field  `yaml:"selectorinputs"`
	Selectors      bool              `yaml:"selectors"`
	Cookies        []string          `yaml:"cookies"`
	Headers        map[string]Strings `yaml:"headers"`
	Captcha        *yaml.Node        `yaml:"captcha"`
	Error          []ErrorBlock      `yaml:"error"`
	Test           *LoginTest        `yaml:"test"`
}

type LoginTest struct {
	Path     string `yaml:"path"`
	Selector string `yaml:"selector"`
}

type ErrorBlock struct {
	Path     string `yaml:"path"`
	Selector string `yaml:"selector"`
	Message  *Field `yaml:"message"`
}

type SearchBlock struct {
	Path             string             `yaml:"path"`
	Paths            []SearchPath       `yaml:"paths"`
	Headers          map[string]Strings `yaml:"headers"`
	Inputs           OrderedMap         `yaml:"inputs"`
	AllowEmptyInputs bool               `yaml:"allowEmptyInputs"`
	KeywordsFilters  []Filter           `yaml:"keywordsfilters"`
	Rows             RowsBlock          `yaml:"rows"`
	Fields           OrderedFields      `yaml:"fields"`
	Error            []ErrorBlock       `yaml:"error"`
}

type SearchPath struct {
	Path           string       `yaml:"path"`
	Method         string       `yaml:"method"`
	Categories     []string     `yaml:"categories"`
	Inputs         OrderedMap   `yaml:"inputs"`
	FollowRedirect bool         `yaml:"followredirect"`
	Response       ResponseSpec `yaml:"response"`
}

type ResponseSpec struct {
	Type                 string `yaml:"type"`
	NoResultsMessage     string `yaml:"noResultsMessage"`
	Attribute            string `yaml:"attribute"`
	JSONResponseSelector string `yaml:"jsonResponseSelector"`
}

type RowsBlock struct {
	Selector                        string   `yaml:"selector"`
	Attribute                       string   `yaml:"attribute"`
	Multiple                        bool     `yaml:"multiple"`
	After                           int      `yaml:"after"`
	Filters                         []Filter `yaml:"filters"`
	DateHeaders                     *Field   `yaml:"dateheaders"`
	Count                           *Field   `yaml:"count"`
	MissingAttributeEqualsNoResults bool     `yaml:"missingAttributeEqualsNoResults"`
}

type DownloadBlk struct {
	Method    string             `yaml:"method"`
	Headers   map[string]Strings `yaml:"headers"`
	Before    *DownloadBefore    `yaml:"before"`
	Selectors []Field            `yaml:"selectors"`
	InfoHash  *InfoHashBlock     `yaml:"infohash"`
}

type DownloadBefore struct {
	Path       string     `yaml:"path"`
	Method     string     `yaml:"method"`
	Inputs     OrderedMap `yaml:"inputs"`
	PathSelect *Field     `yaml:"pathselector"`
}

type InfoHashBlock struct {
	UseBeforeResponse bool  `yaml:"usebeforeresponse"`
	Hash              Field `yaml:"hash"`
	Title             Field `yaml:"title"`
}

type Field struct {
	Selector  string     `yaml:"selector"`
	Attribute string     `yaml:"attribute"`
	Text      string     `yaml:"text"`
	Remove    string     `yaml:"remove"`
	Optional  bool       `yaml:"optional"`
	Default   string     `yaml:"default"`
	Case      OrderedMap `yaml:"case"`
	Filters   []Filter   `yaml:"filters"`
}

type Filter struct {
	Name string
	Args []string
}

type KV struct {
	Key   string
	Value string
}

type OrderedMap []KV

type NamedField struct {
	Name  string
	Field Field
}

type OrderedFields []NamedField

type Strings []string

type FieldOption struct {
	Value any    `json:"value"`
	Name  string `json:"name"`
}

type FormField struct {
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	Type     string        `json:"type"`
	HelpText string        `json:"helpText,omitempty"`
	Options  []FieldOption `json:"options,omitempty"`
	Value    any           `json:"value,omitempty"`
}

func (f *Field) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		f.Text = node.Value
		return nil
	}
	type rawField Field
	var raw rawField
	if err := node.Decode(&raw); err != nil {
		return err
	}
	*f = Field(raw)
	return nil
}

func (f *Filter) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		Name string    `yaml:"name"`
		Args yaml.Node `yaml:"args"`
	}
	if err := node.Decode(&raw); err != nil {
		return err
	}
	f.Name = strings.ToLower(strings.TrimSpace(raw.Name))
	switch raw.Args.Kind {
	case 0:
	case yaml.ScalarNode:
		f.Args = []string{raw.Args.Value}
	case yaml.SequenceNode:
		f.Args = make([]string, 0, len(raw.Args.Content))
		for _, item := range raw.Args.Content {
			f.Args = append(f.Args, item.Value)
		}
	default:
		return fmt.Errorf("cardigann: unsupported filter args kind %d", raw.Args.Kind)
	}
	return nil
}

func (m *OrderedMap) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == 0 || node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("cardigann: expected mapping node, got %d", node.Kind)
	}
	out := make([]KV, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		out = append(out, KV{Key: node.Content[i].Value, Value: node.Content[i+1].Value})
	}
	*m = out
	return nil
}

func (of *OrderedFields) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == 0 || node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("cardigann: expected fields mapping, got %d", node.Kind)
	}
	out := make([]NamedField, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		var field Field
		if err := node.Content[i+1].Decode(&field); err != nil {
			return fmt.Errorf("field %q: %w", node.Content[i].Value, err)
		}
		out = append(out, NamedField{Name: node.Content[i].Value, Field: field})
	}
	*of = out
	return nil
}

func (s *Strings) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case 0:
		return nil
	case yaml.ScalarNode:
		*s = []string{node.Value}
		return nil
	case yaml.SequenceNode:
		out := make([]string, 0, len(node.Content))
		for _, item := range node.Content {
			out = append(out, item.Value)
		}
		*s = out
		return nil
	default:
		return fmt.Errorf("cardigann: expected string or sequence, got %d", node.Kind)
	}
}

var idCleaner = regexp.MustCompile(`[^a-z0-9._-]+`)
var secretSetting = regexp.MustCompile(`(?i)(pass|key|cookie|token|csrf|^pid$|^pin$|mamid|2fa|factorauth|secret)`)

func ParseDefinition(raw []byte) (*Definition, error) {
	var def Definition
	if err := yaml.Unmarshal(raw, &def); err != nil {
		return nil, err
	}
	def.ID = strings.Trim(idCleaner.ReplaceAllString(strings.ToLower(strings.TrimSpace(def.ID)), "-"), "-")
	def.Name = strings.TrimSpace(def.Name)
	def.Description = strings.TrimSpace(def.Description)
	def.Language = strings.TrimSpace(def.Language)
	def.Type = strings.ToLower(strings.TrimSpace(def.Type))
	if def.Encoding == "" {
		def.Encoding = "UTF-8"
	}
	if def.Search.Path != "" && len(def.Search.Paths) == 0 {
		def.Search.Paths = []SearchPath{{Path: def.Search.Path}}
	}
	if err := def.Validate(); err != nil {
		return nil, err
	}
	return &def, nil
}

func (d *Definition) Validate() error {
	if d.ID == "" || d.Name == "" {
		return errors.New("cardigann: definition requires id and name")
	}
	switch d.Type {
	case "public", "private", "semi-private":
	default:
		return fmt.Errorf("cardigann: unsupported indexer type %q", d.Type)
	}
	if len(d.ValidLinks()) == 0 {
		return errors.New("cardigann: definition has no valid site URLs")
	}
	if len(d.Search.Paths) == 0 || d.Search.Rows.Selector == "" {
		return errors.New("cardigann: definition requires search paths and row selector")
	}
	return nil
}

func (d *Definition) Supported() bool {
	if d.Validate() != nil {
		return false
	}
	if d.Login != nil && d.Login.Captcha != nil {
		return false
	}
	if d.Login != nil {
		switch strings.ToLower(strings.TrimSpace(d.Login.Method)) {
		case "", "get", "post", "form", "cookie":
		default:
			return false
		}
	}
	return true
}

func (d *Definition) IsPrivate() bool {
	return d.Type == "private" || d.Type == "semi-private"
}

func validLink(raw string, requireHTTPS bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if requireHTTPS {
		return u.Scheme == "https"
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

func (d *Definition) ValidLinks() []string {
	requireHTTPS := d.IsPrivate()
	out := make([]string, 0, len(d.Links))
	for _, raw := range d.Links {
		if validLink(raw, requireHTTPS) {
			out = append(out, strings.TrimSpace(raw))
		}
	}
	return out
}

func (d *Definition) PrimaryLink() string {
	links := d.ValidLinks()
	if len(links) == 0 {
		return ""
	}
	return links[0]
}

func (d *Definition) CategoryGroups() []string {
	var groups []string
	add := func(cat string) {
		group, _, _ := strings.Cut(cat, "/")
		switch group {
		case "Console", "Movies", "Audio", "PC", "TV", "XXX", "Books", "Other":
			if !slices.Contains(groups, group) {
				groups = append(groups, group)
			}
		}
	}
	for _, cat := range d.Caps.Categories {
		add(cat)
	}
	for _, mapping := range d.Caps.CategoryMappings {
		add(mapping.Cat)
	}
	slices.Sort(groups)
	return groups
}

func (d *Definition) AllCategoryIDs() []string {
	var ids []string
	seen := map[string]bool{}
	for _, mapping := range d.Caps.CategoryMappings {
		if mapping.ID != "" && !seen[mapping.ID] {
			seen[mapping.ID] = true
			ids = append(ids, mapping.ID)
		}
	}
	for id := range d.Caps.Categories {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (d *Definition) CategoryLabel(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if cat, ok := d.Caps.Categories[raw]; ok {
		return cat
	}
	for _, mapping := range d.Caps.CategoryMappings {
		if mapping.ID == raw {
			if mapping.Cat != "" {
				return mapping.Cat
			}
			return mapping.Desc
		}
	}
	return raw
}

func (d *Definition) LoginFields() []FormField {
	mirrors := d.ValidLinks()
	fields := make([]FormField, 0, len(d.Settings)+1)
	if len(mirrors) > 0 {
		opts := make([]FieldOption, 0, len(mirrors))
		for _, m := range mirrors {
			opts = append(opts, FieldOption{Value: m, Name: m})
		}
		fields = append(fields, FormField{
			Name:    "baseUrl",
			Label:   "Tracker address",
			Type:    "select",
			Options: opts,
			Value:   mirrors[0],
		})
	}
	for _, s := range d.Settings {
		kind := strings.ToLower(strings.TrimSpace(s.Type))
		if strings.HasPrefix(kind, "info") || s.Name == "" || s.Name == "apiurl" {
			continue
		}
		label := strings.TrimSpace(s.Label)
		if label == "" {
			label = s.Name
		}
		switch kind {
		case "text":
			f := FormField{Name: s.Name, Label: label, Type: "textbox", Value: stringDefault(s.Default)}
			if secretSetting.MatchString(s.Name) {
				f.Type, f.Value = "password", nil
			}
			fields = append(fields, f)
		case "password":
			fields = append(fields, FormField{Name: s.Name, Label: label, Type: "password"})
		case "checkbox":
			fields = append(fields, FormField{Name: s.Name, Label: label, Type: "checkbox", Value: boolDefault(s.Default)})
		case "select":
			if len(s.Options) == 0 {
				continue
			}
			opts := make([]FieldOption, 0, len(s.Options))
			for _, kv := range s.Options {
				opts = append(opts, FieldOption{Value: kv.Key, Name: kv.Value})
			}
			val := stringDefault(s.Default)
			if val == "" || !slices.ContainsFunc(opts, func(o FieldOption) bool { return o.Value == val }) {
				val = opts[0].Value.(string)
			}
			fields = append(fields, FormField{Name: s.Name, Label: label, Type: "select", Options: opts, Value: val})
		}
	}
	return fields
}

// Configure validates supplied settings against the definition schema and fills defaults.
func (d *Definition) Configure(values map[string]any) (map[string]any, error) {
	fields := d.LoginFields()
	allowed := make(map[string]FormField, len(fields))
	cfg := make(map[string]any, len(fields)+2)
	for _, f := range fields {
		allowed[f.Name] = f
		if f.Value != nil {
			cfg[f.Name] = f.Value
		}
	}
	for _, s := range d.Settings {
		if s.Name == "apiurl" && s.Default != nil {
			cfg[s.Name] = stringDefault(s.Default)
		}
	}
	for name, val := range values {
		f, ok := allowed[name]
		if !ok {
			return nil, fmt.Errorf("unknown tracker setting %q", name)
		}
		switch f.Type {
		case "select":
			s, ok := val.(string)
			if !ok || !slices.ContainsFunc(f.Options, func(o FieldOption) bool { return o.Value == s }) {
				return nil, fmt.Errorf("invalid value for %q", name)
			}
			cfg[name] = s
		case "textbox", "password":
			s, ok := val.(string)
			if !ok || len(s) > 16384 {
				return nil, fmt.Errorf("invalid value for %q", name)
			}
			cfg[name] = s
		case "checkbox":
			b, ok := val.(bool)
			if !ok {
				return nil, fmt.Errorf("invalid value for %q", name)
			}
			cfg[name] = b
		case "number":
			n, ok := val.(float64)
			if !ok {
				return nil, fmt.Errorf("invalid value for %q", name)
			}
			cfg[name] = n
		default:
			return nil, fmt.Errorf("unsupported setting %q", name)
		}
	}
	base, _ := cfg["baseUrl"].(string)
	if base == "" {
		base = d.PrimaryLink()
		cfg["baseUrl"] = base
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	cfg["sitelink"] = base
	return cfg, nil
}

func (d *Definition) AllowedHosts(cfg map[string]any) map[string]bool {
	hosts := map[string]bool{}
	addURL := func(raw string) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = true
		}
	}
	for _, link := range d.Links {
		addURL(link)
	}
	for _, link := range d.LegacyLinks {
		addURL(link)
	}
	if base, ok := cfg["baseUrl"].(string); ok {
		addURL(base)
	}
	if apiURL, ok := cfg["apiurl"].(string); ok && apiURL != "" {
		if strings.Contains(apiURL, "://") {
			addURL(apiURL)
		} else {
			addURL("https://" + apiURL)
		}
	}
	for _, p := range d.Search.Paths {
		if strings.HasPrefix(p.Path, "http://") || strings.HasPrefix(p.Path, "https://") {
			addURL(p.Path)
		}
	}
	return hosts
}

func stringDefault(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func boolDefault(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(x))
		return b
	default:
		return false
	}
}

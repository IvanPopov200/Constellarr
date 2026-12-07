// Command apitypes writes the TypeScript contract for the HTTP API's request and response bodies to stdout.
package main

import (
	"fmt"
	"go/constant"
	"go/types"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/coder/guts"
	"github.com/coder/guts/bindings"
	"github.com/coder/guts/bindings/walk"
	"github.com/coder/guts/config"
	"golang.org/x/tools/go/packages"
)

const module = "github.com/IvanPopov200/Constellarr/backend/internal/"

// responses names the bodies each package's handlers write, and read back whole; every type they reference is generated too.
var responses = map[string][]string{
	"api":            {"folderListing", "healthResponse", "onboarding", "settingsResponse", "source", "testResult"},
	"auth":           {"AuditEntry", "JellyfinStatus", "Role", "Token", "User", "deviceAccess", "pairing", "playbackSession"},
	"discovery":      {"AcceptResult", "AddOptions", "CalendarView", "Comment", "Detail", "Discover", "Explore", "ExploreRow", "ExploreSearch", "List", "MusicItem", "MusicRelease", "Recommendation", "RecommendationList", "Request", "TitleView"},
	"discovery/ai":   {"Config", "TestResult"},
	"downloads":      {"IndexerFailure", "Job", "Storage", "StorageSettings"},
	"events":         {"TorrentFigures", "Transfer"},
	"indexer":        {"Release"},
	"migration":      {"ActiveView", "ApplyInput", "ApplyResult", "FinishResult", "PathCheck", "PlanView", "StatusView", "connectionTest"},
	"movies":         {"AutoSearchResult", "Candidate", "Config", "ConnectionTests", "History", "JellyfinRows", "Movie", "Release", "RenameResult", "SyncResult", "Watchlist"},
	"music":          {"Album", "Artist", "AutomaticResult", "CalendarEntry", "Candidate", "Config", "ConnectionTests", "DiscoverResult", "History", "Release", "RenameResult", "SyncResult"},
	"operations":     {"AlertEventRecord", "Backup", "EventRecord", "RestorePlan", "RestoreResult", "aboutView", "alertRuleView", "alertStateView", "backupConfig", "jobView", "statusView", "updatesView", "webhookView"},
	"quality":        {"Profile"},
	"subtitles":      {"Assignment", "Config", "HistoryEntry", "Job", "LibraryItem", "Output", "Profile", "ProviderStatus", "ProviderTest", "SearchOutcome", "Sidecar", "Stream", "SyncResult", "TranslateResult", "VideoDetail"},
	"torrents":       {"Detail", "Health", "Job", "SearchResponse", "Settings", "Source", "SourceTest", "loginField", "privateEntry", "publicCatalog"},
	"transferpolicy": {"Config", "Snapshot"},
	"tv":             {"CalendarEntry", "Candidate", "Config", "Episode", "History", "Release", "Series"},
}

// requests names the bodies handlers only read; encoding/json leaves an absent field at its zero value, so every field is optional.
var requests = map[string][]string{
	"discovery":  {"AcceptInput", "ApproveInput", "CommentInput", "CreateInput", "ExploreInput", "MusicAddInput", "RecommendationInput", "RejectInput"},
	"downloads":  {"Indexer"},
	"migration":  {"Connection"},
	"movies":     {"AddInput", "BulkInput", "ImportInput", "UpdateInput", "WatchlistInput"},
	"music":      {"AddAlbumInput", "AddArtistInput", "AlbumMonitorInput", "ImportInput", "MonitorInput"},
	"operations": {"alertsConfigInput"},
	"subtitles":  {"DownloadRequest", "ExtractRequest", "SyncRequest", "TranslateRequest"},
	"torrents":   {"SettingsUpdate", "sourceBody"},
	"tv":         {"AddInput", "BulkInput", "GrabInput", "ImportInput", "MonitorInput", "Target"},
	"usenet":     {"Server"},
}

func main() {
	// Run from this module's directory, so the backend module sits two levels up.
	if err := os.Chdir("../.."); err != nil {
		log.Fatal(err)
	}
	parser, err := guts.NewGolangParser()
	if err != nil {
		log.Fatal(err)
	}
	parser.PreserveComments()
	parser.IncludeCustomDeclaration(config.StandardMappings())
	parser.IncludeCustomDeclaration(map[string]guts.TypeOverride{
		"encoding/json.RawMessage": config.OverrideLiteral(bindings.KeywordUnknown),
	})
	// Every backend package is a reference, so a root can use any of their types without listing it.
	if err := parser.IncludeReference("./internal/...", ""); err != nil {
		log.Fatal(err)
	}
	for path := range parser.Pkgs {
		parser.Prefix[path] = prefix(path)
	}
	if err := includeRoots(parser); err != nil {
		log.Fatal(err)
	}
	ts, err := parser.ToTypescript()
	if err != nil {
		log.Fatal(err)
	}
	ts.ApplyMutations(enums(parser), nullSlices, shadowed, config.ExportTypes, config.SimplifyOptional, optionalRequests, config.InterfaceToType, exportNames)
	out, err := ts.SerializeInOrder(func(nodes map[string]bindings.Node) []bindings.Node {
		delete(nodes, "Contract")
		// Sort by the exported name, so a capitalised view sits beside its package's other types.
		return slices.SortedFunc(maps.Values(nodes), func(a, b bindings.Node) int {
			return strings.Compare(a.(*bindings.Alias).Name.Ref(), b.(*bindings.Alias).Name.Ref())
		})
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print("// Generated from the backend's Go structs by `make types`; edit the structs, not this file.\n", strings.Replace(out, "// Code generated by 'guts'. DO NOT EDIT.\n", "", 1))
}

// prefix keeps names unique across packages: movies.Config becomes MoviesConfig.
func prefix(dir string) string {
	name := filepath.Base(dir)
	return strings.ToUpper(name[:1]) + name[1:]
}

func all() map[string][]string {
	roots := maps.Clone(responses)
	for dir, names := range requests {
		roots[dir] = append(slices.Clone(roots[dir]), names...)
	}
	return roots
}

// includeRoots adds a synthetic package whose Contract struct references every root, so guts generates them and what they use.
// Anonymous structs inside roots become named types beside their root, which guts would otherwise leave as unknown.
func includeRoots(parser *guts.GoParser) error {
	contract := types.NewPackage("contract", "contract")
	lifted := map[string]bool{}
	var lift func(name string, t types.Type, owner types.Object)
	lift = func(name string, t types.Type, owner types.Object) {
		switch t := t.(type) {
		case *types.Pointer:
			lift(name, t.Elem(), owner)
		case *types.Slice:
			lift(name, t.Elem(), owner)
		case *types.Map:
			lift(name, t.Elem(), owner)
		case *types.Struct:
			if key := t.String(); !lifted[key] {
				lifted[key] = true
				named := types.NewTypeName(owner.Pos(), owner.Pkg(), name, nil)
				types.NewNamed(named, t, nil)
				contract.Scope().Insert(named)
				id := bindings.Identifier{Name: name, Package: owner.Pkg(), Prefix: parser.Prefix[owner.Pkg().Path()]}
				parser.IncludeCustomDeclaration(map[string]guts.TypeOverride{key: func() bindings.ExpressionType { return bindings.Reference(id) }})
			}
			for i := range t.NumFields() {
				lift(name+exported(t.Field(i).Name()), t.Field(i).Type(), owner)
			}
		}
	}
	var fields []*types.Var
	roots := all()
	for _, dir := range slices.Sorted(maps.Keys(roots)) {
		for _, name := range roots[dir] {
			obj := parser.Pkgs[module+dir].Types.Scope().Lookup(name)
			if obj == nil {
				return fmt.Errorf("root %s.%s does not exist", dir, name)
			}
			fields = append(fields, types.NewField(obj.Pos(), nil, fmt.Sprintf("F%d", len(fields)), obj.Type(), false))
			if st, ok := obj.Type().Underlying().(*types.Struct); ok {
				for i := range st.NumFields() {
					lift(exported(name)+exported(st.Field(i).Name()), st.Field(i).Type(), obj)
				}
			}
		}
	}
	root := types.NewTypeName(fields[0].Pos(), contract, "Contract", nil)
	types.NewNamed(root, types.NewStruct(fields, nil), nil)
	contract.Scope().Insert(root)
	parser.Pkgs["contract"] = &packages.Package{PkgPath: "contract", Types: contract}
	return nil
}

// enums turns a named string type with constants, such as migration.App, into a union of its values.
func enums(parser *guts.GoParser) guts.MutationFunc {
	return func(ts *guts.Typescript) {
		for _, path := range slices.Sorted(maps.Keys(parser.Pkgs)) {
			pkg := parser.Pkgs[path]
			values := map[string][]bindings.ExpressionType{}
			scope := pkg.Types.Scope()
			for _, name := range scope.Names() {
				c, ok := scope.Lookup(name).(*types.Const)
				if !ok || c.Val().Kind() != constant.String {
					continue
				}
				named, ok := c.Type().(*types.Named)
				if !ok {
					continue
				}
				key := parser.Prefix[named.Obj().Pkg().Path()] + named.Obj().Name()
				values[key] = append(values[key], &bindings.LiteralType{Value: constant.StringVal(c.Val())})
			}
			for key, members := range values {
				if node, ok := ts.Node(key); ok {
					if alias, ok := node.(*bindings.Alias); ok {
						alias.Type = bindings.Union(members...)
					}
				}
			}
		}
	}
}

func optionalRequests(ts *guts.Typescript) {
	for dir, names := range requests {
		for _, name := range names {
			node, _ := ts.Node(prefix(dir) + name)
			for _, field := range node.(*bindings.Interface).Fields {
				field.QuestionToken = true
			}
		}
	}
}

// nullSlices marks slices that are not omitempty as nullable, since encoding/json writes a nil slice as null.
func nullSlices(ts *guts.Typescript) {
	ts.ForEach(func(_ string, node bindings.Node) {
		if node, ok := node.(*bindings.Interface); ok {
			for _, field := range node.Fields {
				if _, ok := field.Type.(*bindings.ArrayType); ok && !field.QuestionToken {
					field.Type = bindings.Union(field.Type, &bindings.Null{})
				}
			}
		}
	})
}

// shadowed omits an embedded struct's fields that the outer struct redeclares, as encoding/json lets the outer field win.
func shadowed(ts *guts.Typescript) {
	ts.ForEach(func(_ string, node bindings.Node) {
		outer, ok := node.(*bindings.Interface)
		if !ok {
			return
		}
		for _, clause := range outer.Heritage {
			for i, arg := range clause.Args {
				ref, ok := arg.(*bindings.ReferenceType)
				if !ok {
					continue
				}
				embedded, _ := ts.Node(ref.Name.Ref())
				inner, ok := embedded.(*bindings.Interface)
				if !ok {
					continue
				}
				var names []bindings.ExpressionType
				for _, field := range outer.Fields {
					if slices.ContainsFunc(inner.Fields, func(f *bindings.PropertySignature) bool { return f.Name == field.Name }) {
						names = append(names, &bindings.LiteralType{Value: field.Name})
					}
				}
				if names != nil {
					clause.Args[i] = bindings.Reference(bindings.Identifier{Name: "Omit"}, ref, bindings.Union(names...))
				}
			}
		}
	})
}

// exportNames capitalises unexported Go names, such as operations.statusView, in declarations and references.
func exportNames(ts *guts.Typescript) {
	ts.ForEach(func(_ string, node bindings.Node) { walk.Walk(namer{}, node) })
}

type namer struct{}

func (v namer) Visit(node bindings.Node) walk.Visitor {
	switch n := node.(type) {
	case *bindings.Alias:
		n.Name.Name = exported(n.Name.Name)
	case *bindings.Interface:
		n.Name.Name = exported(n.Name.Name)
	case *bindings.ReferenceType:
		n.Name.Name = exported(n.Name.Name)
	}
	return v
}

func exported(name string) string {
	runes := []rune(name)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

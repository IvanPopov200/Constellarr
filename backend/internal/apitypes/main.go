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

// responses names the bodies handlers write, or read whole, such as a saved configuration; every type they reference is generated too.
var responses = map[string][]string{
	"api":            {"folderListing", "healthResponse", "onboarding", "settingsResponse", "source", "testResult"},
	"auth":           {"AuditEntry", "JellyfinStatus", "Role", "Token", "User", "deviceAccess", "playbackSession"},
	"cloud":          {"Status", "Settings", "Personalization", "Preference"},
	"discovery":      {"AIStatus", "AcceptResult", "AddOptions", "CalendarView", "Comment", "Detail", "Discover", "Explore", "ExploreRow", "ExploreSearch", "List", "MusicItem", "MusicRelease", "Recommendation", "RecommendationInput", "RecommendationList", "Request", "TailoredView", "TitleView", "WatchTonightResult"},
	"discovery/ai":   {"Config", "TestResult"},
	"downloads":      {"Indexer", "IndexerFailure", "Job", "Storage", "StorageSettings"},
	"events":         {"TorrentFigures", "Transfer", "Update"},
	"indexer":        {"Release"},
	"migration":      {"ActiveView", "ApplyInput", "ApplyResult", "FinishResult", "PathCheck", "PlanView", "StatusView", "connectionTest"},
	"movies":         {"AutoSearchResult", "Candidate", "Config", "ConnectionTests", "History", "JellyfinRows", "Movie", "Release", "RenameResult", "SyncResult", "Watchlist"},
	"music":          {"Album", "AlbumPlayback", "Artist", "ArtistPlayback", "AutomaticResult", "CalendarEntry", "Candidate", "Config", "ConnectionTests", "DiscoverResult", "History", "LibraryPlayback", "Release", "RenameResult", "SyncResult"},
	"operations":     {"AlertEventRecord", "Backup", "EventRecord", "RestorePlan", "RestoreResult", "aboutView", "alertRuleView", "alertStateView", "backupConfig", "jobView", "logConfig", "logsView", "statusView", "updatesView", "webhookView"},
	"quality":        {"Profile"},
	"subtitles":      {"Attention", "Config", "EpisodeSubtitles", "HistoryEntry", "Job", "Output", "Profile", "ProviderStatus", "ProviderTest", "ProviderType", "SearchOutcome", "Sidecar", "Stream", "SyncResult", "TranslateResult", "TryAnotherResult", "VideoDetail", "WantedPage"},
	"torrents":       {"Detail", "Health", "Job", "SearchResponse", "Settings", "Source", "SourceTest", "loginField", "privateEntry", "publicCatalog"},
	"transferpolicy": {"Config", "Snapshot"},
	"tv":             {"CalendarEntry", "Candidate", "Config", "Episode", "History", "Release", "Series", "Target"},
	"usenet":         {"Server"},
}

// requests names the bodies handlers only read; their fields are optional unless listed in required.
var requests = map[string][]string{
	"auth":       {"signIn", "jellyfinSetup"},
	"discovery":  {"AcceptInput", "ApproveInput", "CommentInput", "CreateInput", "DismissInput", "ExploreInput", "RejectInput", "WatchTonightInput"},
	"migration":  {"Connection"},
	"movies":     {"AddInput", "BulkInput", "ImportInput", "UpdateInput", "WatchlistInput"},
	"music":      {"AddAlbumInput", "AddArtistInput", "AlbumMonitorInput", "ImportInput", "MonitorInput"},
	"operations": {"alertsConfigInput", "installUpdateInput"},
	"subtitles":  {"DownloadRequest", "ExtractRequest", "SearchMissingRequest", "SyncRequest", "TranslateRequest", "UploadRequest"},
	"torrents":   {"addBody", "settingsBody", "sourceBody"},
	"tv":         {"AddInput", "BulkInput", "GrabInput", "ImportInput", "MonitorInput"},
}

// requestParts names the structs declared inside request bodies, which follow the same rule.
var requestParts []string

// required names the request fields a handler rejects when missing, or overwrites with a zero value when absent.
var required = map[string][]string{
	"AuthJellyfinSetup":                {"url", "apiKey", "name", "password"},
	"AuthSignIn":                       {"name", "password"},
	"DiscoveryCommentInput":            {"body"},
	"DiscoveryCreateInput":             {"mediaType", "providerId", "title"},
	"DiscoveryExploreInput":            {"mediaType", "tmdbId"},
	"DiscoveryRejectInput":             {"reason"},
	"MigrationConnection":              {"app", "url"},
	"MoviesBulkInput":                  {"ids"},
	"MoviesImportInput":                {"rootId", "path"},
	"MusicAddAlbumInput":               {"artistId", "title"},
	"MusicAlbumMonitorInput":           {"monitored"},
	"MusicImportInput":                 {"path"},
	"MusicMonitorInput":                {"monitored"},
	"OperationsAlertsConfigInputRules": {"name", "enabled", "severity", "thresholds"},
	"SubtitlesDownloadRequest":         {"providerId", "fileId"},
	"SubtitlesExtractRequest":          {"streamIndex"},
	"SubtitlesUploadRequest":           {"fileName", "data", "language"},
	"SubtitlesSyncRequest":             {"path", "mode"},
	"SubtitlesTranslateRequest":        {"path", "language"},
	"TorrentsSettingsBody":             {"listenPort", "dhtEnabled", "pexEnabled", "maxActiveJobs", "downloadLimitKBps", "uploadLimitKBps", "seedRatioLimit", "seedTimeLimitMinutes"},
	"TorrentsSourceBody":               {"name", "enabled"},
	"TvBulkInput":                      {"ids"},
	"TvGrabInput":                      {"releaseId"},
	"TvImportInput":                    {"rootId", "seriesId", "path"},
	"TvMonitorInput":                   {"monitored"},
}

// constants narrows string fields to the string constants their package declares under the given name prefixes.
var constants = map[string][]string{
	"DiscoveryCalendarEntry.mediaType":          {"discovery.Media"},
	"DiscoveryCalendarEntry.release":            {"discovery.Release"},
	"DiscoveryCalendarSource.mediaType":         {"discovery.Media"},
	"DiscoveryCandidate.mediaType":              {"discovery.Media"},
	"DiscoveryCreateInput.mediaType":            {"discovery.Media"},
	"DiscoveryDiscover.types":                   {"discovery.Media"},
	"DiscoveryDiscoverResult.mediaType":         {"discovery.Media"},
	"DiscoveryExploreCard.mediaType":            {"discovery.MediaMovie", "discovery.MediaTV"},
	"DiscoveryExploreCard.requestStatus":        {"discovery.Status"},
	"DiscoveryExploreInput.mediaType":           {"discovery.MediaMovie", "discovery.MediaTV"},
	"DiscoveryList.types":                       {"discovery.Media"},
	"DiscoveryRecommendationList.types":         {"discovery.Media"},
	"DiscoveryRequest.mediaType":                {"discovery.Media"},
	"DiscoveryRequest.status":                   {"discovery.Status"},
	"DiscoveryWatchTonightPick.mediaType":       {"discovery.MediaMovie", "discovery.MediaTV"},
	"DownloadsJob.status":                       {"downloads.status", "media.stage"},
	"DownloadsLink.mediaType":                   {"discovery.Media"},
	"MigrationApplyResult.status":               {"migration.status"},
	"MigrationAreaStatus.area":                  {"migration.Media"},
	"MigrationPlanItem.status":                  {"migration.itemPending", "migration.itemDone", "migration.itemFailed", "migration.itemSkipped"},
	"MigrationPlanView.status":                  {"migration.status"},
	"OperationsAlertEventRecord.severity":       {"operations.severity"},
	"OperationsAlertRuleView.severity":          {"operations.severity"},
	"OperationsAlertStateView.severity":         {"operations.severity"},
	"OperationsAlertsConfigInputRules.severity": {"operations.severity"},
	"OperationsEventRecord.severity":            {"operations.severity"},
	"OperationsLogConfig.level":                 {"operations.logLevel"},
	"OperationsUpdateInstallView.stage":         {"operations.updateStage"},
	"TorrentsJob.seedRule":                      {"torrents.seed"},
	"TorrentsJob.source":                        {"torrents.sourceMagnet", "torrents.sourceFile", "torrents.sourceTorznab"},
	"TorrentsJob.status":                        {"torrents.status"},
	"TorrentsProcessing.state":                  {"torrents.processPending", "torrents.processRunning", "torrents.processCompleted", "torrents.processFailed", "torrents.processSkipped"},
	"TransferpolicyConfig.outsideSchedule":      {"transferpolicy.Outside"},
	"TransferpolicyLimit.mode":                  {"transferpolicy.Mode"},
	"TransferpolicyWindow.action":               {"transferpolicy.Action"},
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
	ts.ApplyMutations(enums(parser), narrow(parser), nullSlices, shadowed, optionalEmbeds, config.ExportTypes, config.SimplifyOptional, optionalRequests, config.InterfaceToType, exportNames, lineComments)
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
	out = strings.TrimSpace(strings.Replace(out, "// Code generated by 'guts'. DO NOT EDIT.\n", "", 1))
	fmt.Print("// Generated from the backend's Go structs by `make types`; edit the structs, not this file.\n\n", out, "\n")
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
	lifted, request := map[string]bool{}, false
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
				if request {
					requestParts = append(requestParts, id.Prefix+name)
				}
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
			request = slices.Contains(requests[dir], name)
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

// optionalRequests makes request fields optional unless required lists them.
func optionalRequests(ts *guts.Typescript) {
	names := slices.Clone(requestParts)
	for dir, roots := range requests {
		for _, name := range roots {
			names = append(names, prefix(dir)+name)
		}
	}
	listed := 0
	for _, name := range names {
		node, _ := ts.Node(name)
		iface := node.(*bindings.Interface)
		wanted := required[iface.Name.Prefix+exported(iface.Name.Name)]
		for _, field := range iface.Fields {
			field.QuestionToken = !slices.Contains(wanted, field.Name)
		}
		listed += len(wanted)
	}
	if total := len(slices.Concat(slices.Collect(maps.Values(required))...)); listed != total {
		log.Fatalf("required: %d of %d listed fields belong to no request body", total-listed, total)
	}
}

func narrow(parser *guts.GoParser) guts.MutationFunc {
	return func(ts *guts.Typescript) {
		// Targets use exported names, which unexported views only get later.
		structs := map[string]*bindings.Interface{}
		ts.ForEach(func(_ string, node bindings.Node) {
			if iface, ok := node.(*bindings.Interface); ok {
				structs[iface.Name.Prefix+exported(iface.Name.Name)] = iface
			}
		})
		for _, target := range slices.Sorted(maps.Keys(constants)) {
			var values []bindings.ExpressionType
			seen := map[string]bool{}
			for _, ref := range constants[target] {
				dir, prefix := ref[:strings.LastIndex(ref, ".")], ref[strings.LastIndex(ref, ".")+1:]
				scope := parser.Pkgs[module+dir].Types.Scope()
				for _, name := range scope.Names() {
					if c, ok := scope.Lookup(name).(*types.Const); ok && strings.HasPrefix(name, prefix) && c.Val().Kind() == constant.String && !seen[c.Val().String()] {
						seen[c.Val().String()] = true
						values = append(values, &bindings.LiteralType{Value: constant.StringVal(c.Val())})
					}
				}
			}
			typeName, fieldName, _ := strings.Cut(target, ".")
			iface := structs[typeName]
			field := -1
			if iface != nil {
				field = slices.IndexFunc(iface.Fields, func(f *bindings.PropertySignature) bool { return f.Name == fieldName })
			}
			if values == nil || field < 0 {
				log.Fatalf("constants: %s matches no field or constants", target)
			}
			iface.Fields[field].Type = narrowString(iface.Fields[field].Type, bindings.Union(values...))
		}
	}
}

func narrowString(t bindings.ExpressionType, union bindings.ExpressionType) bindings.ExpressionType {
	switch t := t.(type) {
	case *bindings.ArrayType:
		t.Node = narrowString(t.Node, union)
	case *bindings.UnionType:
		for i := range t.Types {
			t.Types[i] = narrowString(t.Types[i], union)
		}
	case *bindings.LiteralKeyword:
		if *t == bindings.KeywordString {
			return union
		}
	}
	return t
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

// optionalEmbeds wraps a struct embedded through a pointer in Partial, since a nil pointer leaves all of its fields out.
func optionalEmbeds(ts *guts.Typescript) {
	ts.ForEach(func(_ string, node bindings.Node) {
		outer, ok := node.(*bindings.Interface)
		if !ok || outer.Name.Package == nil {
			return
		}
		obj := outer.Name.Package.Scope().Lookup(outer.Name.Name)
		if obj == nil {
			return
		}
		st, ok := obj.Type().Underlying().(*types.Struct)
		if !ok {
			return
		}
		for i := range st.NumFields() {
			pointer, ok := st.Field(i).Type().(*types.Pointer)
			if !st.Field(i).Embedded() || !ok {
				continue
			}
			name := pointer.Elem().(*types.Named).Obj().Name()
			for _, clause := range outer.Heritage {
				for j, arg := range clause.Args {
					ref, _ := arg.(*bindings.ReferenceType)
					if ref != nil && ref.Name.Name == "Omit" {
						ref, _ = ref.Arguments[0].(*bindings.ReferenceType)
					}
					if ref != nil && ref.Name.Name == name {
						clause.Args[j] = bindings.Reference(bindings.Identifier{Name: "Partial"}, arg)
					}
				}
			}
		}
	})
}

// lineComments writes Go doc comments as // lines rather than JSDoc blocks.
func lineComments(ts *guts.Typescript) {
	ts.ForEach(func(_ string, node bindings.Node) { walk.Walk(commenter{}, node) })
}

type commenter struct{}

func (v commenter) Visit(node bindings.Node) walk.Visitor {
	if node, ok := node.(bindings.Commentable); ok {
		comments := node.Comments()
		for i := range comments {
			comments[i].DoNotFormat = true
		}
	}
	return v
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

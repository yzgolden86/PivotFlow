package releaseassets

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func testFiles() (fstest.MapFS, fstest.MapFS) {
	web := fstest.MapFS{
		"console/index.html":    {Data: []byte("<script src=\"assets/app.js\"></script>")},
		"console/assets/app.js": {Data: []byte("console.log('verified')")},
		"auth/index.html":       {Data: []byte("login")},
		".well-known/config":    {Data: []byte("public")},
	}
	source := fstest.MapFS{
		"src/main.ts":       {Data: []byte("export const value = 1")},
		"public/icon.svg":   {Data: []byte("<svg/>")},
		"index.html":        {Data: []byte("<div id=\"root\"></div>")},
		"package.json":      {Data: []byte("{}")},
		"package-lock.json": {Data: []byte("{}")},
		"vite.config.ts":    {Data: []byte("export default {}")},
		"tsconfig.app.json": {Data: []byte("{}")},
		"node_modules/x.js": {Data: []byte("not a build input")},
		".tmp-console.log":  {Data: []byte("not a build input")},
	}
	return web, source
}

func putManifest(t *testing.T, web fstest.MapFS, manifest Manifest) {
	t.Helper()
	payload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	web[ManifestName] = &fstest.MapFile{Data: payload}
}

func testIdentity() Identity {
	return Identity{Version: "v1.2.3", Commit: testCommit, GOOS: "windows", GOARCH: "amd64"}
}

func TestG02ManifestVerifiesEveryEmbeddedFileAndSourceInput(t *testing.T) {
	web, source := testFiles()
	manifest, err := Create(web, source, testCommit)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 4 || len(manifest.SourceFiles) != 7 {
		t.Fatalf("manifest did not cover the build inputs and all public resources: %+v", manifest)
	}
	if manifest.Files[0].Path != ".well-known/config" {
		t.Fatalf("hidden public file was omitted: %+v", manifest.Files)
	}
	putManifest(t, web, manifest)
	if err := Verify(web, manifest); err != nil {
		t.Fatal(err)
	}
	if err := VerifySource(source, manifest); err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(web, testIdentity())
	if err != nil || report.Identity != testIdentity() || len(report.ManifestSHA256) != 64 {
		t.Fatalf("actual embedded inspection failed: %+v, %v", report, err)
	}
}

func TestG02ChangedSourceCannotReusePreviouslyValidatedAssets(t *testing.T) {
	web, source := testFiles()
	manifest, err := Create(web, source, testCommit)
	if err != nil {
		t.Fatal(err)
	}
	source["src/main.ts"] = &fstest.MapFile{Data: []byte("export const value = 2")}
	if err := VerifySource(source, manifest); err == nil {
		t.Fatal("console source changed but old generated assets were accepted")
	}
}

func TestG02SourceFileSetChangesAreRejected(t *testing.T) {
	for _, change := range []string{"add", "delete", "config", "public"} {
		t.Run(change, func(t *testing.T) {
			web, source := testFiles()
			manifest, err := Create(web, source, testCommit)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "add":
				source["src/extra.ts"] = &fstest.MapFile{Data: []byte("new")}
			case "delete":
				delete(source, "src/main.ts")
			case "config":
				source["vite.config.ts"] = &fstest.MapFile{Data: []byte("different")}
			case "public":
				source["public/icon.svg"] = &fstest.MapFile{Data: []byte("<svg>new</svg>")}
			}
			if err := VerifySource(source, manifest); err == nil {
				t.Fatal("changed build input set was accepted")
			}
		})
	}
}

func TestG02EmbeddedFileChangesCannotPassInspection(t *testing.T) {
	for _, change := range []string{"modify", "delete", "extra", "hidden", "symlink"} {
		t.Run(change, func(t *testing.T) {
			web, source := testFiles()
			manifest, err := Create(web, source, testCommit)
			if err != nil {
				t.Fatal(err)
			}
			putManifest(t, web, manifest)
			switch change {
			case "modify":
				web["console/assets/app.js"] = &fstest.MapFile{Data: []byte("stale")}
			case "delete":
				delete(web, "auth/index.html")
			case "extra":
				web["console/assets/old.js"] = &fstest.MapFile{Data: []byte("old")}
			case "hidden":
				web[".secret"] = &fstest.MapFile{Data: []byte("unexpected")}
			case "symlink":
				web["console/assets/link"] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("outside")}
			}
			if _, err := Inspect(web, testIdentity()); err == nil {
				t.Fatal("modified embedded resource set was accepted")
			}
		})
	}
}

func TestG02ManifestRejectsMissingInvalidAndAmbiguousEvidence(t *testing.T) {
	for _, change := range []string{"missing", "version", "commit", "hash", "negative-size", "duplicate", "traversal", "backslash", "case-collision", "self", "empty", "unknown-field", "trailing-json"} {
		t.Run(change, func(t *testing.T) {
			web, source := testFiles()
			manifest, err := Create(web, source, testCommit)
			if err != nil {
				t.Fatal(err)
			}
			if len(manifest.Files) == 0 {
				t.Fatal("manifest must describe the actual embedded files before negative evidence can be exercised")
			}
			switch change {
			case "version":
				manifest.SchemaVersion = 999
			case "commit":
				manifest.SourceCommit = "unknown"
			case "hash":
				manifest.Files[0].SHA256 = strings.Repeat("z", 64)
			case "negative-size":
				manifest.Files[0].Size = -1
			case "duplicate":
				manifest.Files = append(manifest.Files, manifest.Files[0])
			case "traversal":
				manifest.Files[0].Path = "../outside"
			case "backslash":
				manifest.Files[0].Path = "console\\outside"
			case "case-collision":
				asset := manifest.Files[0]
				asset.Path = strings.ToUpper(asset.Path)
				manifest.Files = append(manifest.Files, asset)
			case "self":
				manifest.Files[0].Path = ManifestName
			case "empty":
				manifest.Files = nil
			}
			putManifest(t, web, manifest)
			switch change {
			case "missing":
				delete(web, ManifestName)
			case "unknown-field":
				payload := string(web[ManifestName].Data)
				web[ManifestName].Data = []byte(strings.TrimSuffix(payload, "}") + `,"unverified":true}`)
			case "trailing-json":
				web[ManifestName].Data = append(web[ManifestName].Data, []byte(" {}")...)
			}
			if _, err := Inspect(web, testIdentity()); err == nil {
				t.Fatal("invalid release evidence was accepted")
			}
		})
	}
}

func TestG02InspectorBindsActualBuildIdentityToManifest(t *testing.T) {
	web, source := testFiles()
	manifest, err := Create(web, source, testCommit)
	if err != nil {
		t.Fatal(err)
	}
	putManifest(t, web, manifest)
	for _, identity := range []Identity{
		{Version: "v1.2.3", Commit: strings.Repeat("a", 40), GOOS: "windows", GOARCH: "amd64"},
		{Version: "", Commit: testCommit, GOOS: "windows", GOARCH: "amd64"},
		{Version: "v1.2.3", Commit: testCommit, GOOS: "", GOARCH: "amd64"},
		{Version: "v1.2.3", Commit: testCommit, GOOS: "windows", GOARCH: ""},
	} {
		if _, err := Inspect(web, identity); err == nil {
			t.Fatalf("invalid actual build identity was accepted: %+v", identity)
		}
	}
}

func TestG02ManifestCreationRequiresConsoleEntrypointAndBuildInputs(t *testing.T) {
	web, source := testFiles()
	delete(web, "console/index.html")
	if _, err := Create(web, source, testCommit); err == nil {
		t.Fatal("missing console entrypoint was accepted")
	}
	web, source = testFiles()
	delete(source, "package-lock.json")
	if _, err := Create(web, source, testCommit); err == nil {
		t.Fatal("missing dependency lockfile was accepted")
	}
}

func TestG02SourceRootsRejectSymlinksBeforeInputFiltering(t *testing.T) {
	for _, rootName := range []string{"src", "public"} {
		t.Run(rootName, func(t *testing.T) {
			web, source := testFiles()
			source[rootName] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("outside")}
			if _, err := Create(web, source, testCommit); err == nil {
				t.Fatalf("symlink at build input root %s was silently ignored", rootName)
			}
		})
	}
}

func TestG02ManifestSortsPathsIndependentlyOfDirectoryTraversal(t *testing.T) {
	web, source := testFiles()
	source["src/router.ts"] = &fstest.MapFile{Data: []byte("sibling")}
	source["src/router/index.ts"] = &fstest.MapFile{Data: []byte("nested")}
	web["console/assets/router.js"] = &fstest.MapFile{Data: []byte("sibling")}
	web["console/assets/router/index.js"] = &fstest.MapFile{Data: []byte("nested")}
	manifest, err := Create(web, source, testCommit)
	if err != nil {
		t.Fatalf("valid sibling file and directory layout was rejected: %v", err)
	}
	if err := Verify(web, manifest); err != nil {
		t.Fatal(err)
	}
	if err := VerifySource(source, manifest); err != nil {
		t.Fatal(err)
	}
}

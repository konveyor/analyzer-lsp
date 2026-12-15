package builtin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/go-logr/logr"
	"github.com/go-logr/logr/testr"
	"github.com/konveyor/analyzer-lsp/engine"
	"github.com/konveyor/analyzer-lsp/provider"
	"go.lsp.dev/uri"
	"gopkg.in/yaml.v2"
)

func newLocationForLine(line float64) provider.Location {
	return provider.Location{
		StartPosition: provider.Position{
			Line: line,
		},
		EndPosition: provider.Position{
			Line: line,
		},
	}
}

func Test_builtinServiceClient_getLocation(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
		want    provider.Location
		wantErr bool
	}{
		{
			name:    "search for innerText with leading and trailing newlines",
			path:    "./testdata/pom.xml",
			content: "\n\t\t\tch.qos.logback\n\t\t\tlogback-classic\n\t\t\t1.1.7\n\t\t",
			want:    newLocationForLine(117),
		},
		{
			name:    "search for innerText with spaces in between content",
			path:    "./testdata/pom.xml",
			content: "\n\t<version>0.0.1-SNAPSHOT</version>\n\n\n\t\t<name>Order Management</name>\n\t\t<packaging>war</packaging>\n",
			want:    newLocationForLine(6),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &builtinServiceClient{
				log:           testr.New(t),
				cacheMutex:    sync.RWMutex{},
				locationCache: make(map[string]float64),
			}
			got, err := b.getLocation(context.TODO(), tt.path, tt.content)
			if (err != nil) != tt.wantErr {
				t.Errorf("builtinServiceClient.getLocation() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("builtinServiceClient.getLocation() = %v, want %v", got, tt.want)
			}
		})
	}
}

func BenchmarkFileSearch(b *testing.B) {
	baseLocation, err := filepath.Abs("../../../external-providers/java-external-provider/examples/customers-tomcat-legacy/")
	if err != nil {
		b.Fatalf("error getting base location for benchmark test")
	}
	sc := &builtinServiceClient{
		config: provider.InitConfig{
			Location: baseLocation,
		},
		log:            logr.Discard(),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(logr.Discard()),
	}
	fileSearcher := provider.FileSearcher{
		BasePath: baseLocation,
		FailFast: true,
		Log:      logr.Discard(),
	}
	for i := 0; i < b.N; i++ {
		filePaths, err := fileSearcher.Search(provider.SearchCriteria{
			Patterns: []string{},
		})
		if err != nil {
			b.Fatalf("error running file search for benchmark test")
		}
		sc.performFileContentSearch("Apache License 1.1", filePaths)
	}
}

func Test_builtinServiceClient_Evaluate_InclusionExclusion(t *testing.T) {
	baseLocation := filepath.Join(".", "testdata", "search_scopes")
	baseLocation, err := filepath.Abs(baseLocation)
	if err != nil {
		t.Errorf("builtinServiceClient.Evaluate() unable to run tests, cannot get absolute file path for base location err = %v", err)
		return
	}

	tests := []struct {
		name       string
		capability string
		// this is what we already had before introducing scopes
		includedPathsFromConfig []string
		excludedPathsFromConfig []string
		condition               builtinCondition
		chainTemplate           engine.ChainTemplate
		notifiedFileChanges     []provider.FileChange
		wantFilePaths           []string
		wantErr                 bool
	}{
		{
			name:                    "(Filecontent) No include, no exclude",
			capability:              "filecontent",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
				filepath.Join("dir_a", "dir_b", "ab.txt"),
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:       "(Filecontent) Include using the config (legacy inclusion), no exclude",
			capability: "filecontent",
			includedPathsFromConfig: []string{
				"dir_a/",
			},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
				filepath.Join("dir_a", "dir_b", "ab.txt"),
			},
		},
		{
			name:       "(File) Include using the config (legacy inclusion), no exclude",
			capability: "file",
			includedPathsFromConfig: []string{
				"dir_a",
			},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: ".*.properties",
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
			},
		},
		{
			name:       "(XML) Include using the config (legacy inclusion), no exclude",
			capability: "xml",
			includedPathsFromConfig: []string{
				"dir_b",
			},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.xml"),
				filepath.Join("dir_b", "b.xml"),
			},
		},
		{
			name:       "(JSON) Include using the config (legacy inclusion), no exclude",
			capability: "json",
			includedPathsFromConfig: []string{
				"dir_b",
			},
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.json"),
				filepath.Join("dir_b", "b.json"),
			},
		},
		{
			name:       "(Filecontent) Include using the config (legacy inclusion), with exclude",
			capability: "filecontent",
			includedPathsFromConfig: []string{
				"dir_a/",
				"dir_b/",
			},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:       "(File) Include using the config (legacy inclusion), with exclude",
			capability: "file",
			includedPathsFromConfig: []string{
				"dir_a",
				"dir_b",
			},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: ".*.properties",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "dir_a", "ba.properties"),
			},
		},
		{
			name:       "(XML) Include using the config (legacy inclusion), with exclude",
			capability: "xml",
			includedPathsFromConfig: []string{
				"dir_a",
				"dir_b",
			},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_b"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "dir_b", "ab.xml"),
				filepath.Join("dir_a", "a.xml"),
			},
		},
		{
			name:       "(JSON) Include using the config (legacy inclusion), with exclude",
			capability: "json",
			includedPathsFromConfig: []string{
				"dir_a",
				"dir_b",
			},
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.json"),
				filepath.Join("dir_b", "b.json"),
			},
		},
		{
			name:                    "(Filecontent) Include using the scopes, no exclude",
			capability:              "filecontent",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					filepath.Join("dir_a", "a.txt"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
			},
		},
		{
			name:                    "(File) Include using the scopes, no exclude",
			capability:              "file",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: ".*.properties",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					filepath.Join("dir_b", "b.properties"),
					filepath.Join("dir_b", "dir_a", "ba.properties"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "dir_a", "ba.properties"),
			},
		},
		{
			name:                    "(XML) Include using the scopes, no exclude",
			capability:              "xml",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					filepath.Join("dir_a", "a.xml"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.xml"),
			},
		},
		{
			name:                    "(JSON) Include using the scopes, no exclude",
			capability:              "json",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					filepath.Join("dir_b", "dir_a", "ba.json"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.json"),
			},
		},
		{
			name:                    "(Filecontent) Exclude dir, no include",
			capability:              "filecontent",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:                    "(File) Exclude dir, no include",
			capability:              "file",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: "(.*.txt|.*.properties)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a", "dir_b"),
					filepath.Join(baseLocation, "dir_b", "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:                    "(XML) Exclude dir, no include",
			capability:              "xml",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.xml"),
				filepath.Join("dir_b", "dir_a", "ba.xml"),
			},
		},
		{
			name:                    "(JSON) Exclude dir, no include",
			capability:              "json",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					filepath.Join(baseLocation, "dir_b", "dir_a"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.json"),
				filepath.Join("dir_a", "dir_b", "ab.json"),
				filepath.Join("dir_b", "b.json"),
			},
		},
		{
			name:                    "(Filecontent) Exclude using pattern",
			capability:              "filecontent",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					".*ba.*",
					".*.txt",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
				filepath.Join("dir_b", "b.properties"),
			},
		},
		{
			name:                    "(Filecontent) Exclude using pattern & dir",
			capability:              "filecontent",
			includedPathsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					".*ba.*",
					".*.txt",
					filepath.Join(baseLocation, "dir_a", "dir_b"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_b", "b.properties"),
			},
		},
		{
			name:       "(Filecontent) Exclude using pattern, relative path & dir, with legacy inclusion",
			capability: "filecontent",
			includedPathsFromConfig: []string{
				filepath.Join(baseLocation, "dir_a"),
			},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|<data>)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				ExcludedPaths: []string{
					"a.json",
					filepath.Join("dir_a", "a.properties"),
					filepath.Join(baseLocation, "dir_a", "dir_b"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_a", "a.xml"),
			},
		},
		{
			name:       "(Filecontent) Exclude using pattern, relative path & dir at rule scope, with legacy inclusion & filepath inclusion",
			capability: "filecontent",
			includedPathsFromConfig: []string{
				filepath.Join(baseLocation, "dir_b", "dir_a"),
			},
			excludedPathsFromConfig: []string{
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				"b.json",
				"dir_a",
			},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|<data>|\"description\"|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// in this test, we check if rule scope overrides the
					// global scope
					"dir_b",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
				filepath.Join("dir_b", "b.xml"),
				filepath.Join("dir_b", "dir_a", "ba.json"),
				filepath.Join("dir_b", "dir_a", "ba.xml"),
			},
		},
		{
			name:       "(Filecontent) Exclude using pattern, relative path & dir at provider scope, with legacy inclusion & filepath inclusion",
			capability: "filecontent",
			includedPathsFromConfig: []string{
				filepath.Join(baseLocation, "dir_b", "dir_a"),
			},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|<data>|\"description\"|app.config.property = .*)",
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// in this test, we check if rule scope overrides the
					// global scope
					"dir_b",
				},
				ExcludedPaths: []string{
					filepath.Join("dir_b", "dir_a", "ba.properties"),
					"b.json",
					"dir_a",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
				filepath.Join("dir_b", "b.xml"),
				filepath.Join("dir_b", "dir_a", "ba.json"),
				filepath.Join("dir_b", "dir_a", "ba.xml"),
			},
		},
		{
			name:       "(XML) Include files from cond.Filepaths (single rendered path), no include / exclude",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
					Filepaths: []string{fmt.Sprintf("%s %s",
						filepath.Join(baseLocation, "dir_b", "dir_a", "ba.xml"), filepath.Join(baseLocation, "dir_b", "b.xml")),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.xml"),
				filepath.Join("dir_b", "b.xml"),
			},
		},
		{
			name:       "(XML) Include files from cond.Filepaths (single rendered path), with include",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
					Filepaths: []string{fmt.Sprintf("%s %s",
						filepath.Join(baseLocation, "dir_b", "dir_a", "ba.xml"), filepath.Join(baseLocation, "dir_b", "b.xml")),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// here we test whether intersection works as expected
					filepath.Join("dir_b", "b.xml"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.xml"),
			},
		},
		{
			name:       "(XML) Include files from cond.Filepaths, with include & exclude rule scope",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
					Filepaths: []string{
						filepath.Join("dir_b", "dir_a", "ba.xml"), filepath.Join("dir_b", "b.xml"),
						filepath.Join("dir_a", "dir_b", "ab.xml"), filepath.Join("dir_a", "a.xml"),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// here we test whether intersection works as expected
					filepath.Join("dir_b", "b.xml"),
					filepath.Join("dir_a", "dir_b"),
				},
				ExcludedPaths: []string{
					filepath.Join("dir_b", "dir_a"),
					filepath.Join("dir_a", "a.xml"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.xml"),
				filepath.Join("dir_a", "dir_b", "ab.xml"),
			},
		},
		{
			name:       "(XML) Include files from cond.Filepaths, with include & with notifyFileChanges()",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
					Filepaths: []string{
						"b.xml",
					},
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					filepath.Join("dir_b", "dir_a", "ba.xml"),
				},
			},
			notifiedFileChanges: []provider.FileChange{
				{
					Path:    filepath.Join(baseLocation, "dir_b", "dir_a", "ba.xml"),
					Content: "<data>\n\t<name>Test name</name>\n\t<description>Test description</description>\n</data>",
				},
			},
			wantFilePaths: []string{},
		},
		{
			name:       "(XML) Include files from cond.Filepaths, with include & with notifyFileChanges()",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
					Filepaths: []string{
						"b.xml",
					},
				},
			},
			notifiedFileChanges: []provider.FileChange{
				{
					Path:    filepath.Join(baseLocation, "dir_b", "b.xml"),
					Content: "<data>\n\t<name>Test name</name>\n\t<description>Test description</description>\n</data>",
				},
			},
			wantFilePaths: []string{filepath.Join("dir_b", "b.xml")},
		},
		{
			name:       "(Filecontent) Include files from cond.Filepaths (single rendered path), no include / exclude",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
					Filepaths: []string{fmt.Sprintf("%s %s",
						filepath.Join(baseLocation, "dir_a", "a.txt"), filepath.Join(baseLocation, "dir_b", "b.txt")),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:       "(Filecontent) Include files from cond.Filepaths (single rendered path), with include",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
					Filepaths: []string{fmt.Sprintf("%s %s",
						filepath.Join(baseLocation, "dir_a", "a.txt"), filepath.Join(baseLocation, "dir_b", "b.txt")),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// here we test whether intersection works as expected
					filepath.Join("dir_b", "b.txt"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:       "(Filecontent) Include files from cond.Filepaths, with include & exclude rule scope",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
					Filepaths: []string{
						filepath.Join("dir_a", "a.txt"), filepath.Join("dir_b", "b.txt"),
						filepath.Join("dir_a", "a.properties"), filepath.Join("dir_b", "b.properties"),
					},
				},
			},
			chainTemplate: engine.ChainTemplate{
				Filepaths: []string{
					// here we test whether intersection works as expected
					filepath.Join("dir_b", "b.txt"),
					filepath.Join("dir_a", "a.properties"),
				},
				ExcludedPaths: []string{
					filepath.Join("dir_b", "b.properties"),
					filepath.Join("dir_a", "a.txt"),
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "b.txt"),
				filepath.Join("dir_a", "a.properties"),
			},
		},
	}

	getAbsolutePaths := func(baseLocation string, relativePaths []string) []string {
		absPaths := []string{}
		for _, relPath := range relativePaths {
			absPaths = append(absPaths, filepath.Join(baseLocation, relPath))
		}
		return absPaths
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &builtinServiceClient{
				config: provider.InitConfig{
					Location: baseLocation,
				},
				log: testr.NewWithOptions(t, testr.Options{
					Verbosity: 10,
				}),
				includedPaths:  tt.includedPathsFromConfig,
				excludedDirs:   tt.excludedPathsFromConfig,
				locationCache:  map[string]float64{},
				cacheMutex:     sync.RWMutex{},
				workingCopyMgr: NewTempFileWorkingCopyManger(testr.NewWithOptions(t, testr.Options{Verbosity: 10})),
			}
			p.workingCopyMgr.init()
			defer p.workingCopyMgr.stop()
			chainTemplate := engine.ChainTemplate{
				Filepaths:     getAbsolutePaths(p.config.Location, tt.chainTemplate.Filepaths),
				ExcludedPaths: tt.chainTemplate.ExcludedPaths,
			}
			tt.condition.ProviderContext = provider.ProviderContext{
				Template: map[string]engine.ChainTemplate{
					engine.TemplateContextPathScopeKey: chainTemplate,
				},
			}
			conditionInfo, err := yaml.Marshal(&tt.condition)
			if err != nil {
				t.Errorf("builtinServiceClient.Evaluate() invalid test case, please check if condition is correct")
				return
			}
			for _, change := range tt.notifiedFileChanges {
				p.NotifyFileChanges(context.TODO(), change)
			}
			// working copy manager needs to reconcile the changes
			time.Sleep(time.Second * 1)
			got, err := p.Evaluate(context.TODO(), tt.capability, conditionInfo)
			if (err != nil) != tt.wantErr {
				t.Errorf("builtinServiceClient.Evaluate() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			gotFilepaths := []string{}
			for _, fp := range got.Incidents {
				gotFilepaths = append(gotFilepaths, fp.FileURI.Filename())
			}
			wantFilepaths := getAbsolutePaths(p.config.Location, tt.wantFilePaths)
			sort.Strings(gotFilepaths)
			sort.Strings(wantFilepaths)
			if !reflect.DeepEqual(gotFilepaths, wantFilepaths) {
				t.Errorf("builtinServiceClient.Evaluate() = %v, want %v", gotFilepaths, wantFilepaths)
			}
		})
	}
}

func Test_builtinServiceClient_Evaluate_ExcludeDirs(t *testing.T) {
	baseLocation := filepath.Join(".", "testdata", "search_scopes")
	baseLocation, err := filepath.Abs(baseLocation)
	if err != nil {
		t.Errorf("builtinServiceClient.Evaluate() unable to run tests, cannot get absolute file path for base location err = %v", err)
		return
	}
	tests := []struct {
		name                   string
		capability             string
		condition              builtinCondition
		excludedDirsFromConfig []string
		wantFilePaths          []string
		wantErr                bool
	}{
		{
			name:                   "(filecontent) no exclude, match all",
			capability:             "filecontent",
			excludedDirsFromConfig: []string{},
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.txt"),
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
				filepath.Join("dir_a", "dir_b", "ab.txt"),
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:       "(filecontent) excluded all, match none",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			excludedDirsFromConfig: []string{
				filepath.Join(baseLocation, "dir_a"),
				filepath.Join(baseLocation, "dir_b"),
			},
			wantFilePaths: []string{},
		},
		{
			name:       "(filecontent) dir_a excluded path given, match only inside dir_b",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
			excludedDirsFromConfig: []string{filepath.Join(baseLocation, "dir_a")},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "b.txt"),
			},
		},
		{
			name:                   "(file) no exclude, match all",
			capability:             "file",
			excludedDirsFromConfig: []string{},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: ".*.properties",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
				filepath.Join("dir_b", "b.properties"),
				filepath.Join("dir_b", "dir_a", "ba.properties"),
			},
		},
		{
			name:                   "(file) exclude dir_b, match only dir_a",
			capability:             "file",
			excludedDirsFromConfig: []string{filepath.Join(baseLocation, "dir_b")},
			condition: builtinCondition{
				File: fileCondition{
					Pattern: ".*.properties",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "a.properties"),
				filepath.Join("dir_a", "dir_b", "ab.properties"),
			},
		},
		{
			name:                   "(XML) exclude dir_a",
			capability:             "xml",
			excludedDirsFromConfig: []string{filepath.Join(baseLocation, "dir_a")},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_b", "dir_a", "ba.xml"),
				filepath.Join("dir_b", "b.xml"),
			},
		},
		{
			name:                   "(JSON) exclude dir_b",
			capability:             "json",
			excludedDirsFromConfig: []string{filepath.Join(baseLocation, "dir_b")},
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "dir_b", "ab.json"),
				filepath.Join("dir_a", "a.json"),
			},
		},
		{
			name:       "(XML) Exclude a non existent dir using a relative path",
			capability: "xml",
			// the name of the dir ab intentionally matches file ab.xml
			// this addresses an edge case introduced in PR #1042
			excludedDirsFromConfig: []string{"ab"},
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
			wantFilePaths: []string{
				filepath.Join("dir_a", "dir_b", "ab.xml"),
				filepath.Join("dir_a", "a.xml"),
				filepath.Join("dir_b", "b.xml"),
				filepath.Join("dir_b", "dir_a", "ba.xml"),
			},
		},
	}

	getAbsolutePaths := func(baseLocation string, relativePaths []string) []string {
		absPaths := []string{}
		for _, relPath := range relativePaths {
			absPaths = append(absPaths, filepath.Join(baseLocation, relPath))
		}
		return absPaths
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			sc := &builtinServiceClient{
				config: provider.InitConfig{
					Location: baseLocation,
					ProviderSpecificConfig: map[string]interface{}{
						"excludedDirs": tt.excludedDirsFromConfig,
					},
				},
				excludedDirs:   tt.excludedDirsFromConfig,
				log:            testr.New(t),
				locationCache:  map[string]float64{},
				cacheMutex:     sync.RWMutex{},
				workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
			}
			sc.workingCopyMgr.init()
			defer sc.workingCopyMgr.stop()
			conditionInfo, err := yaml.Marshal(&tt.condition)
			if err != nil {
				t.Errorf("builtinServiceClient.Evaluate() invalid test case, please check if condition is correct")
				return
			}
			got, err := sc.Evaluate(context.TODO(), tt.capability, conditionInfo)
			if (err != nil) != tt.wantErr {
				t.Errorf("builtinServiceClient.Evaluate() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			gotFilepaths := []string{}
			for _, fp := range got.Incidents {
				gotFilepaths = append(gotFilepaths, fp.FileURI.Filename())
			}

			wantFilepaths := getAbsolutePaths(sc.config.Location, tt.wantFilePaths)
			sort.Strings(gotFilepaths)
			sort.Strings(wantFilepaths)
			if !reflect.DeepEqual(gotFilepaths, wantFilepaths) {
				t.Errorf("builtinServiceClient.Evaluate() = %v, want %v", gotFilepaths, wantFilepaths)
			}
		})
	}
}

func Test_builtinServiceClient_performFileContentSearch(t *testing.T) {
	baseLocation := filepath.Join(".", "testdata", "filecontent")
	baseLocation, err := filepath.Abs(baseLocation)
	if err != nil {
		t.Fatalf("unable to get absolute path for testdata: %v", err)
	}

	tests := []struct {
		name        string
		pattern     string
		files       []string
		wantMatches int
		wantFiles   []string // expected files that should have matches
		wantTexts   []string // expected matched text snippets
		wantErr     bool
		description string
	}{
		{
			name:        "literal string match - should use fast bytes.Index",
			pattern:     "fox",
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 2,
			wantFiles:   []string{"simple.txt"},
			wantTexts:   []string{"fox", "fox"},
			description: "Literal string without regex metacharacters uses optimized byte search",
		},
		{
			name:        "simple regex pattern - single line",
			pattern:     "Line [0-9]+:",
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 7,
			wantFiles:   []string{"simple.txt"},
			description: "Simple regex matches multiple lines",
		},
		{
			name:        "regex with word boundary",
			pattern:     `\bquick\b`,
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 2,
			wantFiles:   []string{"simple.txt"},
			wantTexts:   []string{"quick", "quick"},
			description: "Word boundary anchors work correctly",
		},
		{
			name:        "pattern with alternation",
			pattern:     "(fox|dog)",
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 3,
			wantFiles:   []string{"simple.txt"},
			description: "Alternation pattern matches all occurrences",
		},
		{
			name:        "case sensitive match",
			pattern:     "Line",
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 7,
			wantFiles:   []string{"simple.txt"},
			description: "Case-sensitive matching by default",
		},
		{
			name:        "no matches found",
			pattern:     "nonexistent",
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 0,
			wantFiles:   []string{},
			description: "Returns empty result when no matches",
		},
		{
			name:        "pattern with quotes",
			pattern:     `\"fox\"`,
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 1,
			wantFiles:   []string{"simple.txt"},
			description: "Quotes around pattern are trimmed for backwards compatibility",
		},
		{
			name:        "multiline pattern with newline - XML dependency",
			pattern:     `<dependency>\s+<groupId>`,
			files:       []string{filepath.Join(baseLocation, "multiline.xml")},
			wantMatches: 1,
			wantFiles:   []string{"multiline.xml"},
			description: "Pattern with \\s matches across newlines",
		},
		{
			name:        "multiline pattern with negated char class",
			pattern:     `<property[^>]*>`,
			files:       []string{filepath.Join(baseLocation, "multiline.xml")},
			wantMatches: 1,
			wantFiles:   []string{"multiline.xml"},
			description: "Negated character class [^>] triggers multiline search",
		},
		{
			name:        "pattern matching special characters - dots",
			pattern:     `dots\.\.\.`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "Escaped dots match literal dots",
		},
		{
			name:        "pattern matching brackets",
			pattern:     `\[abc\]`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "Escaped brackets match literal brackets",
		},
		{
			name:        "pattern matching braces",
			pattern:     `\{key: value\}`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "Escaped braces match literal braces",
		},
		{
			name:        "pattern matching pipe character",
			pattern:     `\|\|\|`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "Escaped pipes match literal pipes",
		},
		{
			name:        "pattern matching backslashes",
			pattern:     `\\path\\to\\file`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "Double backslashes match literal backslashes",
		},
		{
			name:        "pattern matching slashes",
			pattern:     `/path/to/file`,
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 1,
			wantFiles:   []string{"special_chars.txt"},
			description: "slashes match path like things",
		},
		{
			name:        "pattern with \\s+ matches whitespace",
			pattern:     `with\s+tabs`,
			files:       []string{filepath.Join(baseLocation, "whitespace.txt")},
			wantMatches: 1,
			wantFiles:   []string{"whitespace.txt"},
			description: "Whitespace pattern \\s triggers multiline search",
		},
		{
			name:    "multiple files - search all",
			pattern: "test",
			files: []string{
				filepath.Join(baseLocation, "simple.txt"),
				filepath.Join(baseLocation, "special_chars.txt"),
				filepath.Join(baseLocation, "whitespace.txt"),
			},
			wantMatches: 0, // "test" doesn't appear in simple.txt
			description: "Search across multiple files",
		},
		{
			name:        "empty file list",
			pattern:     "anything",
			files:       []string{},
			wantMatches: 0,
			wantFiles:   []string{},
			description: "Empty file list returns no matches",
		},
		{
			name:        "multiline XML attribute pattern",
			pattern:     `name="config"[^>]*value="test-value"`,
			files:       []string{filepath.Join(baseLocation, "multiline.xml")},
			wantMatches: 1,
			wantFiles:   []string{"multiline.xml"},
			description: "Pattern spanning multiple lines in XML attributes",
		},
		{
			name:        "literal match of common word",
			pattern:     "Test",
			files:       []string{filepath.Join(baseLocation, "special_chars.txt")},
			wantMatches: 11,
			wantFiles:   []string{"special_chars.txt"},
			description: "Literal string appears multiple times",
		},
		{
			name:        "pattern at start of line",
			pattern:     `^Line`,
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 7,
			wantFiles:   []string{"simple.txt"},
			description: "Anchor ^ matches start of line",
		},
		{
			name:        "pattern at end of line",
			pattern:     `dog$`,
			files:       []string{filepath.Join(baseLocation, "simple.txt")},
			wantMatches: 1,
			wantFiles:   []string{"simple.txt"},
			description: "Anchor $ matches end of line",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := &builtinServiceClient{
				config: provider.InitConfig{
					Location: baseLocation,
				},
				log: testr.NewWithOptions(t, testr.Options{
					Verbosity: 20,
				}),
				locationCache:  map[string]float64{},
				cacheMutex:     sync.RWMutex{},
				workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
			}

			results, err := sc.performFileContentSearch(tt.pattern, tt.files)
			if (err != nil) != tt.wantErr {
				t.Errorf("performFileContentSearch() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if len(results) != tt.wantMatches {
				t.Errorf("%s: got %d matches, want %d matches", tt.description, len(results), tt.wantMatches)
				for i, result := range results {
					fileName := filepath.Base(uri.URI(result.positionParams.TextDocument.URI).Filename())
					t.Logf("  Match %d: line %d, file %s, text: %q",
						i+1, result.positionParams.Position.Line, fileName, result.match)
				}
				return
			}

			// Verify expected files contain matches
			if len(tt.wantFiles) > 0 {
				gotFiles := make(map[string]bool)
				for _, result := range results {
					fileName := filepath.Base(uri.URI(result.positionParams.TextDocument.URI).Filename())
					gotFiles[fileName] = true
				}
				for _, wantFile := range tt.wantFiles {
					if !gotFiles[wantFile] {
						t.Errorf("%s: expected file %s to have matches, but it didn't", tt.description, wantFile)
					}
				}
			}

			// Verify matched texts if specified
			if len(tt.wantTexts) > 0 {
				gotTexts := []string{}
				for _, result := range results {
					gotTexts = append(gotTexts, result.match)
				}
				if !reflect.DeepEqual(gotTexts, tt.wantTexts) {
					t.Errorf("%s: got matched texts %v, want %v", tt.description, gotTexts, tt.wantTexts)
				}
			}

			// Verify all results have valid line numbers
			for i, result := range results {
				if result.positionParams.Position.Line == 0 {
					t.Errorf("%s: result %d has invalid line number 0", tt.description, i)
				}
			}
		})
	}
}

func TestFindRegexp2MatchesAfterMultibyteText(t *testing.T) {
	const content = "ééé\nmatch"
	regex, err := regexp2.Compile(`(?<=\n)match`, regexp2.Multiline)
	if err != nil {
		t.Fatal(err)
	}
	spans, err := findRegexp2Matches(content, regex)
	if err != nil {
		t.Fatal(err)
	}
	results := buildFileSearchResults("sample.txt", []byte(content), spans)
	if len(results) != 1 {
		t.Fatalf("got %d matches, want 1", len(results))
	}
	position := results[0].positionParams.Position
	if position.Line != 2 || position.Character != 0 {
		t.Errorf("got position %+v, want line 2, character 0", position)
	}
}

func Test_builtinServiceClient_performFileContentSearch_Multiline(t *testing.T) {
	baseLocation := filepath.Join(".", "testdata")
	baseLocation, err := filepath.Abs(baseLocation)
	if err != nil {
		t.Fatalf("unable to get absolute path for testdata: %v", err)
	}

	tests := []struct {
		name         string
		pattern      string
		filePattern  string
		wantMatches  int
		wantLineNums []int // expected line numbers for matches
		description  string
	}{
		{
			name:         "multiline pattern matches across newlines",
			pattern:      `<Masthead[^>]*>[^<]*<MastheadToggle`,
			filePattern:  `\.(j|t)sx?$`,
			wantMatches:  2,
			wantLineNums: []int{8, 14}, // lines 8 and 14 (1-based)
			description:  "Should match both multiline (line 8) and single-line (line 14) JSX",
		},
		{
			name:         "multiline pattern with alternative matches MastheadBrand",
			pattern:      `<Masthead[^>]*>[^<]*<MastheadBrand`,
			filePattern:  `\.(j|t)sx?$`,
			wantMatches:  1,
			wantLineNums: []int{17}, // line 17 only (1-based) - line 8 has MastheadToggle in between
			description:  "Should match multiline patterns with lots of whitespace",
		},
		{
			name:         "combined pattern with OR",
			pattern:      `<Masthead[^>]*>[^<]*<MastheadToggle|<Masthead[^>]*>[^<]*<MastheadBrand`,
			filePattern:  `\.(j|t)sx?$`,
			wantMatches:  3,
			wantLineNums: []int{8, 14, 17}, // 8=multiline MastheadToggle, 14=single-line MastheadToggle, 17=multiline MastheadBrand (all 1-based)
			description:  "Should match all multiline and single-line occurrences",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := &builtinServiceClient{
				config: provider.InitConfig{
					Location: baseLocation,
				},
				log:            testr.New(t),
				locationCache:  map[string]float64{},
				cacheMutex:     sync.RWMutex{},
				workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
			}

			condition := builtinCondition{
				Filecontent: fileContentCondition{
					Pattern:     tt.pattern,
					FilePattern: tt.filePattern,
				},
			}

			conditionInfo, err := yaml.Marshal(&condition)
			if err != nil {
				t.Fatalf("failed to marshal condition: %v", err)
			}

			got, err := sc.Evaluate(context.TODO(), "filecontent", conditionInfo)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}

			if len(got.Incidents) != tt.wantMatches {
				t.Errorf("%s: got %d matches, want %d matches", tt.description, len(got.Incidents), tt.wantMatches)
				for i, incident := range got.Incidents {
					t.Logf("  Match %d: line %d, file %s", i+1, incident.LineNumber, incident.FileURI.Filename())
				}
			}

			// Verify line numbers
			gotLineNums := []int{}
			for _, incident := range got.Incidents {
				if filepath.Base(incident.FileURI.Filename()) == "multiline-test.tsx" {
					gotLineNums = append(gotLineNums, *incident.LineNumber)
				}
			}
			sort.Ints(gotLineNums)

			if !reflect.DeepEqual(gotLineNums, tt.wantLineNums) {
				t.Errorf("%s: got line numbers %v, want %v", tt.description, gotLineNums, tt.wantLineNums)
			}
		})
	}
}

func Test_builtinServiceClient_Prepare_BuildsFileIndex(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	sc := &builtinServiceClient{
		config: provider.InitConfig{
			Location: baseLocation,
		},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	// Build a simple condition
	cond := builtinCondition{
		File: fileCondition{
			Pattern: "*.txt",
		},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	conditionsByCap := []provider.ConditionsByCap{
		{
			Cap:        "file",
			Conditions: [][]byte{condBytes},
		},
	}

	err = sc.Prepare(context.TODO(), conditionsByCap)
	if err != nil {
		t.Fatalf("Prepare() returned error: %v", err)
	}

	if !sc.prepared {
		t.Error("expected prepared to be true after successful Prepare()")
	}

	if len(sc.fileIndex) == 0 {
		t.Error("expected fileIndex to be non-empty after Prepare()")
	}

	// Verify all files in the testdata directory are indexed
	expectedFiles := []string{
		"dir_a/a.json", "dir_a/a.properties", "dir_a/a.txt", "dir_a/a.xml",
		"dir_a/dir_b/ab.json", "dir_a/dir_b/ab.properties", "dir_a/dir_b/ab.txt", "dir_a/dir_b/ab.xml",
		"dir_b/b.json", "dir_b/b.properties", "dir_b/b.txt", "dir_b/b.xml",
		"dir_b/dir_a/ba.json", "dir_b/dir_a/ba.properties", "dir_b/dir_a/ba.txt", "dir_b/dir_a/ba.xml",
	}
	for _, expected := range expectedFiles {
		absExpected := filepath.Join(baseLocation, expected)
		found := false
		for _, f := range sc.fileIndex {
			if f == absExpected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected file %q in fileIndex but not found", absExpected)
		}
	}
}

func Test_builtinServiceClient_Prepare_FailureFallback(t *testing.T) {
	sc := &builtinServiceClient{
		config: provider.InitConfig{
			Location: "/nonexistent/path/that/should/not/exist",
		},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	err := sc.Prepare(context.TODO(), []provider.ConditionsByCap{})
	if err != nil {
		t.Errorf("Prepare() returned error: %v, expected nil for graceful fallback", err)
	}

	// prepared should remain false
	if sc.prepared {
		t.Error("expected prepared to be false after Prepare() with invalid path")
	}
}

func Test_builtinServiceClient_Prepare_UnionOfScopes(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	sc := &builtinServiceClient{
		config: provider.InitConfig{
			Location: baseLocation,
		},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	// Create conditions scoped to different directories
	condA := builtinCondition{
		File: fileCondition{Pattern: "*.txt"},
		ProviderContext: provider.ProviderContext{
			Template: map[string]engine.ChainTemplate{
				engine.TemplateContextPathScopeKey: {
					Filepaths: []string{filepath.Join(baseLocation, "dir_a")},
				},
			},
		},
	}
	condB := builtinCondition{
		File: fileCondition{Pattern: "*.xml"},
		ProviderContext: provider.ProviderContext{
			Template: map[string]engine.ChainTemplate{
				engine.TemplateContextPathScopeKey: {
					Filepaths: []string{filepath.Join(baseLocation, "dir_b")},
				},
			},
		},
	}

	condABytes, err := yaml.Marshal(&condA)
	if err != nil {
		t.Fatalf("failed to marshal condA: %v", err)
	}
	condBBytes, err := yaml.Marshal(&condB)
	if err != nil {
		t.Fatalf("failed to marshal condB: %v", err)
	}

	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "file", Conditions: [][]byte{condABytes}},
		{Cap: "file", Conditions: [][]byte{condBBytes}},
	}

	err = sc.Prepare(context.TODO(), conditionsByCap)
	if err != nil {
		t.Fatalf("Prepare() returned error: %v", err)
	}

	if !sc.prepared {
		t.Error("expected prepared to be true")
	}

	// The union of scopes should include files from both dir_a and dir_b.
	// Use HasPrefix on relative paths to avoid false matches (e.g., dir_b/dir_a/).
	hasDirA := false
	hasDirB := false
	for _, f := range sc.fileIndex {
		rel, err := filepath.Rel(baseLocation, f)
		if err != nil {
			continue
		}
		if strings.HasPrefix(rel, "dir_a"+string(filepath.Separator)) || rel == "dir_a" {
			hasDirA = true
		}
		if strings.HasPrefix(rel, "dir_b"+string(filepath.Separator)) || rel == "dir_b" {
			hasDirB = true
		}
	}

	if !hasDirA {
		t.Error("expected fileIndex to contain files from dir_a (union of scopes)")
	}
	if !hasDirB {
		t.Error("expected fileIndex to contain files from dir_b (union of scopes)")
	}
}

// Test_builtinServiceClient_Evaluate_WithCache verifies that Evaluate() produces
// identical results when using the cached file index (after Prepare()) vs the
// traditional per-call FileSearcher walk. Tests all filesystem-accessing capabilities.
func Test_builtinServiceClient_Evaluate_WithCache(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	tests := []struct {
		name       string
		capability string
		condition  builtinCondition
	}{
		{
			name:       "file — match .properties files",
			capability: "file",
			condition: builtinCondition{
				File: fileCondition{Pattern: ".*.properties"},
			},
		},
		{
			name:       "file — match .txt files",
			capability: "file",
			condition: builtinCondition{
				File: fileCondition{Pattern: "*.txt"},
			},
		},
		{
			name:       "filecontent — match content pattern",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern: "(fox|app.config.property = .*)",
				},
			},
		},
		{
			name:       "filecontent — with filePattern filter",
			capability: "filecontent",
			condition: builtinCondition{
				Filecontent: fileContentCondition{
					Pattern:     "(fox|app.config.property = .*)",
					FilePattern: "*.txt",
				},
			},
		},
		{
			name:       "xml — XPath query",
			capability: "xml",
			condition: builtinCondition{
				XML: xmlCondition{
					XPath: "//name[text()='Test name']",
				},
			},
		},
		{
			name:       "json — XPath query",
			capability: "json",
			condition: builtinCondition{
				JSON: jsonCondition{
					XPath: "//name",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := testr.NewWithOptions(t, testr.Options{Verbosity: 10})

			newClient := func() *builtinServiceClient {
				sc := &builtinServiceClient{
					config: provider.InitConfig{
						Location: baseLocation,
					},
					log:            log,
					locationCache:  map[string]float64{},
					cacheMutex:     sync.RWMutex{},
					workingCopyMgr: NewTempFileWorkingCopyManger(log),
				}
				sc.workingCopyMgr.init()
				return sc
			}

			// Run WITHOUT Prepare (fallback path)
			clientNoPrepare := newClient()
			defer clientNoPrepare.workingCopyMgr.stop()

			condBytes, err := yaml.Marshal(&tt.condition)
			if err != nil {
				t.Fatalf("failed to marshal condition: %v", err)
			}
			resultNoPrepare, errNoPrepare := clientNoPrepare.Evaluate(
				context.TODO(), tt.capability, condBytes)

			// Run WITH Prepare (cached path)
			clientWithPrepare := newClient()
			defer clientWithPrepare.workingCopyMgr.stop()

			conditionsByCap := []provider.ConditionsByCap{
				{Cap: tt.capability, Conditions: [][]byte{condBytes}},
			}
			if err := clientWithPrepare.Prepare(context.TODO(), conditionsByCap); err != nil {
				t.Fatalf("Prepare() failed: %v", err)
			}
			if !clientWithPrepare.prepared {
				t.Fatal("expected prepared to be true")
			}

			resultWithPrepare, errWithPrepare := clientWithPrepare.Evaluate(
				context.TODO(), tt.capability, condBytes)

			// Both branches are expected to succeed in this table.
			if errNoPrepare != nil || errWithPrepare != nil {
				t.Fatalf("unexpected Evaluate error: noPrepare=%v, withPrepare=%v",
					errNoPrepare, errWithPrepare)
			}

			// Compare matched
			if resultNoPrepare.Matched != resultWithPrepare.Matched {
				t.Errorf("Matched mismatch: noPrepare=%v, withPrepare=%v",
					resultNoPrepare.Matched, resultWithPrepare.Matched)
			}

			// Compare incident file paths
			getFilePaths := func(resp provider.ProviderEvaluateResponse) []string {
				paths := []string{}
				for _, inc := range resp.Incidents {
					paths = append(paths, inc.FileURI.Filename())
				}
				sort.Strings(paths)
				return paths
			}

			pathsNoPrepare := getFilePaths(resultNoPrepare)
			pathsWithPrepare := getFilePaths(resultWithPrepare)

			if !reflect.DeepEqual(pathsNoPrepare, pathsWithPrepare) {
				t.Errorf("incident file paths mismatch:\n  noPrepare:   %v\n  withPrepare: %v",
					pathsNoPrepare, pathsWithPrepare)
			}

			// Compare incident count
			if len(resultNoPrepare.Incidents) != len(resultWithPrepare.Incidents) {
				t.Errorf("incident count mismatch: noPrepare=%d, withPrepare=%d",
					len(resultNoPrepare.Incidents), len(resultWithPrepare.Incidents))
			}

			// Compare incident variables (matchingText, matchingXML, matchingJSON, etc.)
			// Build maps keyed by (filePath, variableKey) → value for order-independent comparison
			type varEntry struct {
				file string
				key  string
			}
			getVarMap := func(resp provider.ProviderEvaluateResponse) map[varEntry]interface{} {
				m := map[varEntry]interface{}{}
				for _, inc := range resp.Incidents {
					for k, v := range inc.Variables {
						m[varEntry{file: inc.FileURI.Filename(), key: k}] = v
					}
				}
				return m
			}
			varsNoPrepare := getVarMap(resultNoPrepare)
			varsWithPrepare := getVarMap(resultWithPrepare)
			if !reflect.DeepEqual(varsNoPrepare, varsWithPrepare) {
				t.Errorf("incident variables mismatch:\n  noPrepare:   %v\n  withPrepare: %v",
					varsNoPrepare, varsWithPrepare)
			}
		})
	}
}

// Test_builtinServiceClient_Evaluate_NoPrepare_Fallback confirms Evaluate() works
// correctly when Prepare() was never called (backward compatibility).
func Test_builtinServiceClient_Evaluate_NoPrepare_Fallback(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	sc := &builtinServiceClient{
		config: provider.InitConfig{
			Location: baseLocation,
		},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	// Verify prepared is false (Prepare() never called)
	if sc.prepared {
		t.Fatal("expected prepared to be false when Prepare() was never called")
	}

	cond := builtinCondition{
		File: fileCondition{Pattern: "*.txt"},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	result, err := sc.Evaluate(context.TODO(), "file", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() returned error: %v", err)
	}

	if !result.Matched {
		t.Error("expected Matched to be true — .txt files exist in testdata")
	}

	if len(result.Incidents) == 0 {
		t.Error("expected incidents for .txt file matches")
	}
}

// Test_builtinServiceClient_Prepare_EmptyConditions verifies Prepare() with
// an empty conditionsByCap still walks and caches all files.
func Test_builtinServiceClient_Prepare_EmptyConditions(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	err = sc.Prepare(context.TODO(), []provider.ConditionsByCap{})
	if err != nil {
		t.Fatalf("Prepare() returned error: %v", err)
	}

	if !sc.prepared {
		t.Error("expected prepared to be true even with empty conditions")
	}

	if len(sc.fileIndex) == 0 {
		t.Error("expected fileIndex to contain files from base path even with empty conditions")
	}
}

// Test_builtinServiceClient_Prepare_EmptyBaseDir verifies Prepare() with an empty
// directory sets prepared=true with an empty fileIndex.
func Test_builtinServiceClient_Prepare_EmptyBaseDir(t *testing.T) {
	emptyDir := t.TempDir()

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: emptyDir},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 10}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	err := sc.Prepare(context.TODO(), []provider.ConditionsByCap{})
	if err != nil {
		t.Fatalf("Prepare() returned error: %v", err)
	}

	if !sc.prepared {
		t.Error("expected prepared to be true for empty directory")
	}

	if len(sc.fileIndex) != 0 {
		t.Errorf("expected empty fileIndex for empty directory, got %d files", len(sc.fileIndex))
	}

	// Evaluate should return no matches
	cond := builtinCondition{
		File: fileCondition{Pattern: "*.txt"},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	result, err := sc.Evaluate(context.TODO(), "file", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() returned error: %v", err)
	}

	if result.Matched {
		t.Error("expected no matches from empty directory")
	}
}

// Test_incidentCaching_scopeFiltering verifies that per-rule scope filtering
// works correctly when incidents are served from cache.
func Test_incidentCaching_scopeFiltering(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	// Use a filecontent condition that matches files in both dir_a and dir_b
	cond := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "fox"},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	// Create client and Prepare with the condition
	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	// Evaluate without scope — should match all files
	resultAll, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}

	// Now scope to dir_a only by adding ProviderContext to the condition
	dirAPath, _ := filepath.Abs(filepath.Join(baseLocation, "dir_a"))
	scopedCond := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "fox"},
		ProviderContext: provider.ProviderContext{
			Template: map[string]engine.ChainTemplate{
				engine.TemplateContextPathScopeKey: {
					Filepaths: []string{dirAPath},
				},
			},
		},
	}
	scopedCondBytes, err := yaml.Marshal(&scopedCond)
	if err != nil {
		t.Fatalf("failed to marshal scoped condition: %v", err)
	}

	resultScoped, err := sc.Evaluate(context.TODO(), "filecontent", scopedCondBytes)
	if err != nil {
		t.Fatalf("scoped Evaluate() failed: %v", err)
	}

	// Scoped result should have strictly fewer incidents
	// "fox" appears in a.txt, ab.txt, b.txt (3 files) but NOT ba.txt
	// dir_a scope includes a.txt and ab.txt only (2 files)
	if len(resultScoped.Incidents) >= len(resultAll.Incidents) {
		t.Errorf("scoped result (%d) should have fewer incidents than unscoped (%d)",
			len(resultScoped.Incidents), len(resultAll.Incidents))
	}

	// All scoped incidents should be within dir_a
	for _, inc := range resultScoped.Incidents {
		path := inc.FileURI.Filename()
		if !strings.Contains(path, "dir_a") {
			t.Errorf("scoped incident outside dir_a: %s", path)
		}
	}
}

// Test_incidentCaching_chainedFallback verifies that chained conditions (with
// Filepaths) fall back to the non-cached path.
func Test_incidentCaching_chainedFallback(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	// Chained condition: filecontent with explicit Filepaths
	aPath, _ := filepath.Abs(filepath.Join(baseLocation, "dir_a", "a.txt"))
	cond := builtinCondition{
		Filecontent: fileContentCondition{
			Pattern:   "fox",
			Filepaths: []string{aPath},
		},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	// Prepare — should skip chained condition
	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	// Verify chained condition was NOT cached
	key := makeIncidentCacheKey("filecontent", cond)
	if _, exists := sc.incidentCache[key]; exists {
		t.Error("expected chained condition to NOT be in cache")
	}

	// Evaluate should still work via fallback
	result, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}

	if !result.Matched {
		t.Error("expected chained condition to match via fallback")
	}

	// Should only match the single specified file
	if len(result.Incidents) == 0 {
		t.Error("expected at least one incident")
	}
	for _, inc := range result.Incidents {
		if !strings.HasSuffix(inc.FileURI.Filename(), "a.txt") {
			t.Errorf("unexpected file in chained result: %s", inc.FileURI.Filename())
		}
	}
}

// Test_incidentCaching_multipleConditions verifies that multiple conditions
// of the same capability with different patterns each get their own cache
// entry and return correct, independent results.
func Test_incidentCaching_multipleConditions(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	// Two filecontent conditions with different patterns
	condFox := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "fox"},
	}
	condTest := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "Test"},
	}
	condFoxBytes, err := yaml.Marshal(&condFox)
	if err != nil {
		t.Fatalf("failed to marshal condFox: %v", err)
	}
	condTestBytes, err := yaml.Marshal(&condTest)
	if err != nil {
		t.Fatalf("failed to marshal condTest: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	// Prepare with both conditions
	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condFoxBytes, condTestBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	// Verify both cache keys exist
	keyFox := makeIncidentCacheKey("filecontent", condFox)
	keyTest := makeIncidentCacheKey("filecontent", condTest)
	if keyFox == keyTest {
		t.Fatal("expected different cache keys for different patterns")
	}
	if _, exists := sc.incidentCache[keyFox]; !exists {
		t.Error("expected cache entry for 'fox' pattern")
	}
	if _, exists := sc.incidentCache[keyTest]; !exists {
		t.Error("expected cache entry for 'Test' pattern")
	}

	// Evaluate each and verify independent results
	resultFox, err := sc.Evaluate(context.TODO(), "filecontent", condFoxBytes)
	if err != nil {
		t.Fatalf("Evaluate(fox) failed: %v", err)
	}
	resultTest, err := sc.Evaluate(context.TODO(), "filecontent", condTestBytes)
	if err != nil {
		t.Fatalf("Evaluate(Test) failed: %v", err)
	}

	// "fox" appears in .txt files, "Test" appears in .xml and .json files
	// They should have different incident sets
	if len(resultFox.Incidents) == 0 {
		t.Error("expected incidents for 'fox' pattern")
	}
	if len(resultTest.Incidents) == 0 {
		t.Error("expected incidents for 'Test' pattern")
	}

	// Verify the matched text is correct for each
	for _, inc := range resultFox.Incidents {
		text, ok := inc.Variables["matchingText"].(string)
		if !ok {
			t.Errorf("fox incident missing matchingText variable: %v", inc.Variables)
			continue
		}
		if !strings.Contains(text, "fox") {
			t.Errorf("fox result has wrong match text: %s", text)
		}
	}
	for _, inc := range resultTest.Incidents {
		text, ok := inc.Variables["matchingText"].(string)
		if !ok {
			t.Errorf("Test incident missing matchingText variable: %v", inc.Variables)
			continue
		}
		if !strings.Contains(text, "Test") {
			t.Errorf("Test result has wrong match text: %s", text)
		}
	}
}

// Test_incidentCaching_workingCopyInvalidation verifies that when a file change
// is notified, the cache is invalidated for the original file and refreshed
// with the working copy content via the cache refresh worker.
func Test_incidentCaching_workingCopyInvalidation(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	cond := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "fox"},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	// Evaluate before any changes — should find "fox" in a.txt
	resultBefore, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() before change failed: %v", err)
	}
	if !resultBefore.Matched {
		t.Fatal("expected match before file change")
	}

	aPath, _ := filepath.Abs(filepath.Join(baseLocation, "dir_a", "a.txt"))
	foundBefore := false
	for _, inc := range resultBefore.Incidents {
		if inc.FileURI.Filename() == aPath {
			foundBefore = true
			break
		}
	}
	if !foundBefore {
		t.Fatalf("expected incident for %s before change", aPath)
	}

	// Notify a change that replaces "fox" with "cat" in a.txt
	sc.NotifyFileChanges(context.TODO(), provider.FileChange{
		Path:    aPath,
		Content: "The quick brown cat jumps over the lazy dog",
		Saved:   false,
	})

	// Wait for working copy manager to write the file and
	// cache refresh worker to re-process it.
	time.Sleep(2 * time.Second)

	// Evaluate after change — "fox" should no longer match in a.txt
	resultAfter, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() after change failed: %v", err)
	}

	for _, inc := range resultAfter.Incidents {
		if inc.FileURI.Filename() == aPath {
			t.Errorf("expected no incident for %s after replacing 'fox' with 'cat', got match: %v",
				aPath, inc.Variables["matchingText"])
		}
	}
}

func Test_incidentCaching_workingCopyStillMatches(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	cond := builtinCondition{
		Filecontent: fileContentCondition{Pattern: "fox"},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	aPath, _ := filepath.Abs(filepath.Join(baseLocation, "dir_a", "a.txt"))

	// Notify a change that still contains "fox" but with extra text
	sc.NotifyFileChanges(context.TODO(), provider.FileChange{
		Path:    aPath,
		Content: "The quick brown fox jumps over the lazy dog\nand more fox here",
		Saved:   false,
	})

	// Wait for cache refresh to complete
	time.Sleep(2 * time.Second)

	// Evaluate — should still find "fox" in a.txt via cache hit
	result, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() after change failed: %v", err)
	}

	found := false
	for _, inc := range result.Incidents {
		if inc.FileURI.Filename() == aPath {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected incident for %s after WC change that still contains 'fox', but got none", aPath)
	}
}

func Test_matchesFilePattern_relPath(t *testing.T) {
	tests := []struct {
		name     string
		pattern  string
		relPath  string
		baseName string
		want     bool
	}{
		{
			name:     "regex matches relPath only",
			pattern:  "dir_b/.*\\.txt",
			relPath:  "dir_a/dir_b/ab.txt",
			baseName: "ab.txt",
			want:     true,
		},
		{
			name:     "regex does not match baseName alone",
			pattern:  "dir_b/.*\\.txt",
			relPath:  "dir_a/a.txt",
			baseName: "a.txt",
			want:     false,
		},
		{
			name:     "glob matches baseName",
			pattern:  "*.txt",
			relPath:  "dir_a/a.txt",
			baseName: "a.txt",
			want:     true,
		},
		{
			name:     "regex matches baseName",
			pattern:  `a\.txt`,
			relPath:  "dir_a/a.txt",
			baseName: "a.txt",
			want:     true,
		},
		{
			name:     "no match at all",
			pattern:  "dir_c/.*\\.xml",
			relPath:  "dir_a/a.txt",
			baseName: "a.txt",
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, _ := regexp.Compile(tt.pattern)
			got := matchesFilePattern(compiled, tt.pattern, tt.relPath, tt.baseName)
			if got != tt.want {
				t.Errorf("matchesFilePattern(%q, %q, %q) = %v, want %v",
					tt.pattern, tt.relPath, tt.baseName, got, tt.want)
			}
		})
	}
}

// Test_incidentCaching_filePatternWithDirComponent verifies that a filePattern
// containing a directory component (e.g., "dir_b/.*\.txt") correctly filters
// files by relative path through the full Prepare/Evaluate pipeline.
func Test_incidentCaching_filePatternWithDirComponent(t *testing.T) {
	baseLocation, err := filepath.Abs(filepath.Join(".", "testdata", "search_scopes"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})

	// filePattern "dir_b/.*\.txt" should match files whose relative path
	// contains "dir_b/" — i.e., dir_a/dir_b/ab.txt and dir_b/b.txt
	// but NOT dir_a/a.txt (relPath doesn't match)
	cond := builtinCondition{
		Filecontent: fileContentCondition{
			Pattern:     "fox",
			FilePattern: `dir_b/.*\.txt`,
		},
	}
	condBytes, err := yaml.Marshal(&cond)
	if err != nil {
		t.Fatalf("failed to marshal condition: %v", err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: baseLocation},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	conditionsByCap := []provider.ConditionsByCap{
		{Cap: "filecontent", Conditions: [][]byte{condBytes}},
	}
	if err := sc.Prepare(context.TODO(), conditionsByCap); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}

	result, err := sc.Evaluate(context.TODO(), "filecontent", condBytes)
	if err != nil {
		t.Fatalf("Evaluate() failed: %v", err)
	}

	// Expect exactly 2 incidents: ab.txt (in dir_a/dir_b/) and b.txt (in dir_b/)
	// dir_a/a.txt contains "fox" but its relPath doesn't match "dir_b/.*\.txt"
	if len(result.Incidents) != 2 {
		t.Fatalf("expected 2 incidents, got %d", len(result.Incidents))
	}

	matchedFiles := map[string]bool{}
	for _, inc := range result.Incidents {
		matchedFiles[filepath.Base(inc.FileURI.Filename())] = true
	}
	if !matchedFiles["ab.txt"] {
		t.Error("expected incident from ab.txt (dir_a/dir_b/ab.txt)")
	}
	if !matchedFiles["b.txt"] {
		t.Error("expected incident from b.txt (dir_b/b.txt)")
	}
}

// newNamePatternClient builds a client over a small tree whose directory
// names are chosen to confuse a full path match (see issues 1083 and 1092).
func newNamePatternClient(t *testing.T) (*builtinServiceClient, string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), "test-project")
	files := map[string]string{
		"hibernate-rules/unrelated.txt":      "needle",
		"hibernate-rules/hibernate-core.jar": "needle",
		"lib/hibernate-orm.jar":              "needle",
		"src/Main.java":                      "needle",
		"src/test/App.java":                  "needle",
		"conf/application.yml":               "needle",
		"conf/application-dev.yml":           "needle",
		"conf/old/my-application.yml":        "needle",
		"docker/Dockerfile":                  "needle",
		"docker/Dockerfile.prod":             "needle",
		"Dockerfile-docs/README.md":          "needle",
	}
	for name, content := range files {
		p := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	log := testr.NewWithOptions(t, testr.Options{Verbosity: 5})
	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: base},
		log:            log,
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(log),
	}
	sc.workingCopyMgr.init()
	t.Cleanup(sc.workingCopyMgr.stop)
	return sc, base
}

func Test_builtinServiceClient_Evaluate_NamePatterns(t *testing.T) {
	tests := []struct {
		name       string
		capability string
		condition  builtinCondition
		want       []string
		wantErr    bool
	}{
		{
			name:       "file pattern matches the directory name (unchanged behaviour)",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{Pattern: `hibernate.*`}},
			want: []string{
				"hibernate-rules/hibernate-core.jar", "hibernate-rules/unrelated.txt", "lib/hibernate-orm.jar",
			},
		},
		{
			name:       "file namePattern skips files that only have a matching directory",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{NamePattern: `^hibernate.*\.jar$`}},
			want:       []string{"hibernate-rules/hibernate-core.jar", "lib/hibernate-orm.jar"},
		},
		{
			name:       "file namePattern is not fooled by the repository path",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{NamePattern: `test`}},
			want:       []string{},
		},
		{
			name:       "file namePattern for Dockerfiles ignores a Dockerfile-docs directory",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{NamePattern: `^Dockerfile.*`}},
			want:       []string{"docker/Dockerfile", "docker/Dockerfile.prod"},
		},
		{
			name:       "file pattern and namePattern are ANDed",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{Pattern: `^/lib/`, NamePattern: `\.jar$`}},
			want:       []string{"lib/hibernate-orm.jar"},
		},
		{
			name:       "file needs pattern or namePattern",
			capability: "file",
			condition:  builtinCondition{File: fileCondition{}},
			wantErr:    true,
		},
		{
			name:       "filecontent filePattern exclusion by repository path is unchanged",
			capability: "filecontent",
			condition:  builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilePattern: `test-project/.*\.java$`}},
			want:       []string{},
		},
		{
			name:       "filecontent filenamePattern is not fooled by the repository path",
			capability: "filecontent",
			condition:  builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilenamePattern: `\.java$`}},
			want:       []string{"src/Main.java", "src/test/App.java"},
		},
		{
			name:       "filecontent filenamePattern ignores matching directories",
			capability: "filecontent",
			condition:  builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilenamePattern: `^hibernate.*`}},
			want:       []string{"hibernate-rules/hibernate-core.jar", "lib/hibernate-orm.jar"},
		},
		{
			name:       "filecontent filenamePattern anchored application files",
			capability: "filecontent",
			condition: builtinCondition{Filecontent: fileContentCondition{
				Pattern: "needle", FilenamePattern: `^application(-[a-zA-Z0-9]+)?\.(properties|yaml|yml)$`,
			}},
			want: []string{"conf/application-dev.yml", "conf/application.yml"},
		},
		{
			name:       "filecontent filePattern and filenamePattern are ANDed",
			capability: "filecontent",
			condition: builtinCondition{Filecontent: fileContentCondition{
				Pattern: "needle", FilePattern: `^/conf/`, FilenamePattern: `^application\.yml$`,
			}},
			want: []string{"conf/application.yml"},
		},
		{
			name:       "filecontent filenamePattern with a glob",
			capability: "filecontent",
			condition:  builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilenamePattern: "*.jar"}},
			want:       []string{"hibernate-rules/hibernate-core.jar", "lib/hibernate-orm.jar"},
		},
		{
			name:       "filecontent filenamePattern is part of the content match",
			capability: "filecontent",
			condition:  builtinCondition{Filecontent: fileContentCondition{Pattern: "absent", FilenamePattern: `\.java$`}},
			want:       []string{},
		},
	}

	for _, tt := range tests {
		for _, prepared := range []bool{false, true} {
			mode := "walk"
			if prepared {
				mode = "prepared"
			}
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				sc, base := newNamePatternClient(t)
				condBytes, err := yaml.Marshal(&tt.condition)
				if err != nil {
					t.Fatalf("failed to marshal condition: %v", err)
				}
				if prepared && !tt.wantErr {
					err := sc.Prepare(context.TODO(), []provider.ConditionsByCap{
						{Cap: tt.capability, Conditions: [][]byte{condBytes}},
					})
					if err != nil {
						t.Fatalf("Prepare() failed: %v", err)
					}
				}

				res, err := sc.Evaluate(context.TODO(), tt.capability, condBytes)
				if tt.wantErr {
					if err == nil {
						t.Fatal("expected an error")
					}
					return
				}
				if err != nil {
					t.Fatalf("Evaluate() failed: %v", err)
				}

				got := map[string]bool{}
				for _, inc := range res.Incidents {
					rel, err := filepath.Rel(base, inc.FileURI.Filename())
					if err != nil {
						t.Fatal(err)
					}
					got[filepath.ToSlash(rel)] = true
				}
				gotList := make([]string, 0, len(got))
				for f := range got {
					gotList = append(gotList, f)
				}
				sort.Strings(gotList)
				if !reflect.DeepEqual(gotList, tt.want) && !(len(gotList) == 0 && len(tt.want) == 0) {
					t.Errorf("matched files = %v, want %v", gotList, tt.want)
				}
			})
		}
	}
}

// Two filecontent conditions that differ only in filenamePattern must not
// share an incident cache entry.
func Test_makeIncidentCacheKey_FilenamePattern(t *testing.T) {
	a := builtinCondition{Filecontent: fileContentCondition{Pattern: "x", FilenamePattern: `\.java$`}}
	b := builtinCondition{Filecontent: fileContentCondition{Pattern: "x", FilenamePattern: `\.xml$`}}
	c := builtinCondition{Filecontent: fileContentCondition{Pattern: "x"}}
	if makeIncidentCacheKey("filecontent", a) == makeIncidentCacheKey("filecontent", b) {
		t.Error("conditions with different filenamePattern share a cache key")
	}
	if makeIncidentCacheKey("filecontent", a) == makeIncidentCacheKey("filecontent", c) {
		t.Error("filenamePattern is missing from the cache key")
	}
}

// The old key joined the three filecontent fields with "-", so these two
// conditions both became "needle-.*dir-sub-file.txt".
func Test_makeIncidentCacheKey_SeparatorInPatterns(t *testing.T) {
	a := builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilePattern: ".*dir", FilenamePattern: "sub-file.txt"}}
	b := builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilePattern: ".*dir-sub", FilenamePattern: "file.txt"}}
	if makeIncidentCacheKey("filecontent", a) == makeIncidentCacheKey("filecontent", b) {
		t.Error("conditions that only move a dash between fields share a cache key")
	}
	// the older pattern/filePattern pair had the same problem
	c := builtinCondition{Filecontent: fileContentCondition{Pattern: "a-b", FilePattern: "c"}}
	d := builtinCondition{Filecontent: fileContentCondition{Pattern: "a", FilePattern: "b-c"}}
	if makeIncidentCacheKey("filecontent", c) == makeIncidentCacheKey("filecontent", d) {
		t.Error("pattern and filePattern are not kept apart in the cache key")
	}
	a2 := a
	if makeIncidentCacheKey("filecontent", a) != makeIncidentCacheKey("filecontent", a2) {
		t.Error("identical conditions should share a cache key")
	}
}

// Prepare must keep both conditions whose joined key used to be identical, and
// each Evaluate must only return its own files.
func Test_builtinServiceClient_Prepare_DashCollidingConditions(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"xdir/sub-file.txt", "xdir-sub/file.txt"} {
		full := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("a needle here\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	condA := builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilePattern: ".*dir", FilenamePattern: "sub-file.txt"}}
	condB := builtinCondition{Filecontent: fileContentCondition{Pattern: "needle", FilePattern: ".*dir-sub", FilenamePattern: "file.txt"}}
	bytesA, err := yaml.Marshal(&condA)
	if err != nil {
		t.Fatal(err)
	}
	bytesB, err := yaml.Marshal(&condB)
	if err != nil {
		t.Fatal(err)
	}

	sc := &builtinServiceClient{
		config:         provider.InitConfig{Location: dir},
		log:            testr.NewWithOptions(t, testr.Options{Verbosity: 5}),
		locationCache:  map[string]float64{},
		cacheMutex:     sync.RWMutex{},
		workingCopyMgr: NewTempFileWorkingCopyManger(testr.New(t)),
	}
	sc.workingCopyMgr.init()
	defer sc.workingCopyMgr.stop()

	conds := []provider.ConditionsByCap{{Cap: "filecontent", Conditions: [][]byte{bytesA, bytesB, bytesA}}}
	if err := sc.Prepare(context.TODO(), conds); err != nil {
		t.Fatalf("Prepare() failed: %v", err)
	}
	if len(sc.allParsedConditions) != 2 {
		t.Fatalf("expected 2 parsed conditions (duplicate dropped, colliding pair kept), got %d", len(sc.allParsedConditions))
	}

	for name, tc := range map[string]struct {
		cond []byte
		want string
	}{
		"A": {bytesA, "xdir/sub-file.txt"},
		"B": {bytesB, "xdir-sub/file.txt"},
	} {
		res, err := sc.Evaluate(context.TODO(), "filecontent", tc.cond)
		if err != nil {
			t.Fatalf("Evaluate(%s) failed: %v", name, err)
		}
		if len(res.Incidents) != 1 {
			t.Fatalf("Evaluate(%s) returned %d incidents, want 1", name, len(res.Incidents))
		}
		got := res.Incidents[0].FileURI.Filename()
		if !strings.HasSuffix(filepath.ToSlash(got), tc.want) {
			t.Errorf("Evaluate(%s) matched %s, want %s", name, got, tc.want)
		}
	}
}

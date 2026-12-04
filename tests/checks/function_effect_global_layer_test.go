package checks_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// The Go mutation resolver shares one read-only layer of package globals
// across every function in a package, and its branch snapshots skip those
// globals. This fixture spreads one package over two files (so functions
// from both resolve against the same layer, concurrently) and mixes global
// mutations inside if/else, switch, select, for, range and closures with
// query-only functions that read the same globals inside the same constructs.
// The exact hidden-mutation set pins that sharing and skipping changed no
// finding.
const globalLayerRegistrySource = `package registry

import "strings"

var entries = map[string]int{}

var order []string

var counter int

var strings2 = strings.ToUpper

type Entry struct{ Name string }

var current = &Entry{}

func GetEntry(name string, fresh bool) int {
	if fresh {
		entries[name] = len(name)
	} else {
		local := map[string]int{}
		local[name] = 1
	}
	return entries[name]
}

func GetCount(names []string) int {
	total := 0
	for _, name := range names {
		switch {
		case strings.HasPrefix(name, "x"):
			total++
		default:
			total += len(name)
		}
	}
	return total + counter
}

func FindName(names []string) string {
	var found string
	for _, found = range names {
		if found != "" {
			break
		}
	}
	return found
}

func IsReady(flag bool) bool {
	record := func() { order = append(order, "ready") }
	if flag {
		record()
	}
	return flag
}

func GetCurrent(name string) *Entry {
	alias := current
	if name != "" {
		alias.Name = name
	}
	return alias
}
`

const globalLayerLookupSource = `package registry

import "sort"

var sort2 = []string{}

func GetSorted(items []string, reverse bool) []string {
	copied := append([]string(nil), items...)
	if reverse {
		sort.Sort(sort.Reverse(sort.StringSlice(copied)))
	} else {
		sort.Strings(copied)
	}
	return copied
}

func GetOrder(limit int) []string {
	for index := 0; index < limit; index++ {
		select {
		default:
			sort2 = append(sort2, "x")
		}
	}
	return sort2
}

func IsKnown(name string) bool {
	_, ok := entries[name]
	return ok
}

func GetTotal(values []int) int {
	sum := 0
	for _, value := range values {
		if value > 0 {
			sum += value
		} else {
			counter++
		}
	}
	return sum
}
`

func TestGoHiddenMutationAcrossSharedPackageGlobals(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "registry.go"), globalLayerRegistrySource)
	writeFile(t, filepath.Join(dir, "lookup.go"), globalLayerLookupSource)

	report := runQualityPrecisionScan(t, qualityPrecisionConfig(dir))

	got := make([]string, 0)
	for _, finding := range findingsForRule(report, "function.hidden-mutation") {
		got = append(got, fmt.Sprintf("%s:%d %s", filepath.Base(finding.Path), finding.Line, finding.Message))
	}
	sort.Strings(got)
	want := []string{
		"lookup.go:17 function GetOrder mutates state owned by global through append",
		"lookup.go:32 function GetTotal mutates state owned by global through counter",
		"registry.go:17 function GetEntry mutates state owned by global through entries",
		"registry.go:58 function GetCurrent mutates state owned by global through alias",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("function.hidden-mutation findings:\ngot  %q\nwant %q", got, want)
	}
}

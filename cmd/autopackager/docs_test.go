package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	flags "github.com/jessevdk/go-flags"

	"github.com/dihedron/autopackager/internal/descriptor"
)

func guide(t *testing.T) string {
	t.Helper()
	chapters, err := filepath.Glob("../../docs/guide/[0-9][0-9]-*.md")
	if err != nil || len(chapters) == 0 {
		t.Fatal("no chapters", err)
	}
	var all strings.Builder
	for _, c := range chapters {
		b, err := os.ReadFile(c)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

// SPEC-002 AC4
func TestGuideCoversCommands(t *testing.T) {
	text := guide(t)
	var walk func(prefix string, c *flags.Command)
	walk = func(prefix string, c *flags.Command) {
		groups := c.Groups()
		for i := 0; i < len(groups); i++ { // embedded option structs are subgroups
			groups = append(groups, groups[i].Groups()...)
		}
		for _, g := range groups {
			for _, o := range g.Options() {
				if o.LongName != "help" && !strings.Contains(text, "--"+o.LongName) {
					t.Errorf("option --%s of %q is not in the guide", o.LongName, prefix)
				}
			}
		}
		for _, sub := range c.Commands() {
			walk(prefix+" "+sub.Name, sub)
		}
		if len(c.Commands()) == 0 && !strings.Contains(text, prefix) {
			t.Errorf("command %q is not in the guide", prefix)
		}
	}
	var o options
	walk("autopackager", flags.NewParser(&o, flags.Default).Command)
}

// SPEC-002 AC4
func TestGuideCoversDescriptor(t *testing.T) {
	text := guide(t)
	var walk func(reflect.Type)
	walk = func(rt reflect.Type) {
		switch rt.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			walk(rt.Elem())
		case reflect.Struct:
			for f := range rt.Fields() {
				key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
				if key == "" || key == "-" {
					continue
				}
				if !strings.Contains(text, "`"+key+"`") && !strings.Contains(text, "."+key+"`") {
					t.Errorf("descriptor key %q is not in the guide", key)
				}
				if key != "package" { // nFPM's own schema
					walk(f.Type)
				}
			}
		}
	}
	walk(reflect.TypeFor[descriptor.Descriptor]())
}

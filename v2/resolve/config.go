/* Copyright 2018 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package resolve

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/label"
)

// FindRuleWithOverride searches the current configuration for user-specified
// dependency resolution overrides. Overrides specified later (in configuration
// files in deeper directories, or closer to the end of the file) are
// returned first. If no override is found, label.NoLabel is returned.
func FindRuleWithOverride(c *config.Config, imp ImportSpec, lang string) (label.Label, bool) {
	rc := getResolveConfig(c)
	if dep, ok := rc.findOverride(imp, lang); ok {
		return dep, true
	}
	if len(rc.regexpOverrides) == 0 {
		return label.NoLabel, false
	}
	// The regexp scan depends only on the import, the language and the
	// regexpOverrides of rc, which never change after rc is built. The same
	// import is resolved many times, so remember the answer, misses included.
	key := overrideKey{imp: imp, lang: lang}
	if r, ok := rc.regexpCache[key]; ok {
		return r.dep, r.ok
	}
	dep, ok := rc.findRegexpOverride(imp, lang)
	if rc.regexpCache == nil {
		rc.regexpCache = make(map[overrideKey]regexpOverrideResult)
	}
	rc.regexpCache[key] = regexpOverrideResult{dep: dep, ok: ok}
	return dep, ok
}

func (rc *resolveConfig) findRegexpOverride(imp ImportSpec, lang string) (label.Label, bool) {
	for i := len(rc.regexpOverrides) - 1; i >= 0; i-- {
		o := rc.regexpOverrides[i]
		if o.matches(imp, lang) {
			return o.resolveRegexpDep(imp), true
		}
	}
	return label.NoLabel, false
}

type regexpOverrideResult struct {
	dep label.Label
	ok  bool
}

type overrideKey struct {
	imp  ImportSpec
	lang string
}

type regexpOverrideSpec struct {
	ImpLang  string
	ImpRegex *regexp.Regexp
	lang     string
	dep      label.Label
}

func (o regexpOverrideSpec) matches(imp ImportSpec, lang string) bool {
	return imp.Lang == o.ImpLang &&
		o.ImpRegex.MatchString(imp.Imp) &&
		(o.lang == "" || o.lang == lang)
}

func (o regexpOverrideSpec) resolveRegexpDep(imp ImportSpec) label.Label {
	// If "$" is found in the dependency string, then backreferences exist and
	// ReplaceAllString() should be run on the string to substitute in the
	// correct replacement strings to build the label.
	if !strings.Contains(o.dep.String(), "$") {
		return o.dep
	}
	resolvedDepWithRegex := o.ImpRegex.ReplaceAllString(imp.Imp, o.dep.String())
	resolvedLabel, err := label.Parse(resolvedDepWithRegex)
	if err != nil {
		return o.dep
	}

	return resolvedLabel
}

type resolveConfig struct {
	overrides       map[overrideKey]label.Label
	regexpOverrides []regexpOverrideSpec
	parent          *resolveConfig

	// regexpCache remembers the result of scanning regexpOverrides for an
	// import and language, including misses. A repository with many
	// resolve_regexp directives would otherwise rescan all of them every time
	// the same import is resolved. It is not safe for concurrent use: Gazelle
	// resolves dependencies from a single goroutine.
	regexpCache map[overrideKey]regexpOverrideResult
}

// newResolveConfig creates a new resolveConfig with the given overrides and
// regexpOverrides. If the new overrides are the same as the parent's, the
// parent is returned instead.
func newResolveConfig(parent *resolveConfig, newOverrides map[overrideKey]label.Label, regexpOverrides []regexpOverrideSpec) *resolveConfig {
	if len(newOverrides) == 0 && len(regexpOverrides) == len(parent.regexpOverrides) {
		return parent
	}
	return &resolveConfig{
		overrides:       newOverrides,
		regexpOverrides: regexpOverrides,
		parent:          parent,
	}
}

// findOverride searches the current configuration for an override matching
// the given import and language. If no override is found, the parent
// configuration is searched recursively.
func (rc *resolveConfig) findOverride(imp ImportSpec, lang string) (label.Label, bool) {
	key := overrideKey{imp: imp, lang: lang}
	if dep, ok := rc.overrides[key]; ok {
		return dep, ok
	}
	if rc.parent != nil {
		return rc.parent.findOverride(imp, lang)
	}
	return label.NoLabel, false
}

const resolveName = "_resolve"

func getResolveConfig(c *config.Config) *resolveConfig {
	return c.Exts[resolveName].(*resolveConfig)
}

var _ config.Configurer = (*Configurer)(nil)

type Configurer struct{}

func (*Configurer) KnownDirectives() []string {
	return []string{"resolve", "resolve_regexp"}
}

func (*Configurer) Configure(ctx context.Context, args config.ConfigureArgs) error {
	c := args.Config
	rel := args.Rel
	f := args.File
	if _, ok := c.Exts[resolveName]; !ok {
		c.Exts[resolveName] = &resolveConfig{}
	}
	if f == nil || len(f.Directives) == 0 {
		return nil
	}

	rc := getResolveConfig(c)
	var newOverrides map[overrideKey]label.Label
	regexpOverrides := rc.regexpOverrides[:len(rc.regexpOverrides):len(rc.regexpOverrides)]

	var errs []error
	for _, d := range f.Directives {
		if d.Key == "resolve" {
			parts := strings.Fields(d.Value)
			key := overrideKey{}
			var lbl string
			if len(parts) == 3 {
				key.imp.Lang = parts[0]
				key.lang = parts[0]
				key.imp.Imp = parts[1]
				lbl = parts[2]
			} else if len(parts) == 4 {
				key.imp.Lang = parts[0]
				key.lang = parts[1]
				key.imp.Imp = parts[2]
				lbl = parts[3]
			} else {
				errs = append(errs, fmt.Errorf("could not parse directive: %s\n\texpected gazelle:resolve source-language [import-language] import-string label", d.Value))
				continue
			}
			dep, err := label.Parse(lbl)
			if err != nil {
				errs = append(errs, fmt.Errorf("gazelle:resolve %s: %v", d.Value, err))
				continue
			}
			dep = dep.Abs("", rel)
			if newOverrides == nil {
				newOverrides = make(map[overrideKey]label.Label, len(f.Directives))
			}
			newOverrides[key] = dep
		} else if d.Key == "resolve_regexp" {
			parts := strings.Fields(d.Value)
			o := regexpOverrideSpec{}
			var lbl string
			if len(parts) == 3 {
				o.ImpLang = parts[0]
				var err error
				o.ImpRegex, err = regexp.Compile(parts[1])
				if err != nil {
					errs = append(errs, fmt.Errorf("gazelle:resolve_regexp %s: %v", d.Value, err))
					continue
				}
				lbl = parts[2]
			} else if len(parts) == 4 {
				o.ImpLang = parts[0]
				o.lang = parts[1]
				var err error
				o.ImpRegex, err = regexp.Compile(parts[2])
				if err != nil {
					errs = append(errs, fmt.Errorf("gazelle:resolve_regexp %s: %v", d.Value, err))
					continue
				}

				lbl = parts[3]
			} else {
				errs = append(errs, fmt.Errorf("could not parse directive: %s\n\texpected gazelle:resolve_regexp source-language [import-language] import-string-regex label", d.Value))
				continue
			}
			var err error
			o.dep, err = label.Parse(lbl)
			if err != nil {
				errs = append(errs, fmt.Errorf("gazelle:resolve_regexp %s: %v", d.Value, err))
				continue
			}
			o.dep = o.dep.Abs("", rel)
			regexpOverrides = append(regexpOverrides, o)
		}
	}

	c.Exts[resolveName] = newResolveConfig(rc, newOverrides, regexpOverrides)
	return errors.Join(errs...)
}

/* Copyright 2026 The Bazel Authors. All rights reserved.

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

package rule

import (
	"errors"
	"fmt"
	"sort"

	bzl "github.com/bazel-contrib/buildtools/v10/build"
)

// MergeRules copies information from src into dst, usually discarding
// information in dst when they have the same attributes.
//
// If dst is marked with a "# keep" comment, either above the rule or as
// a suffix, nothing will be changed.
//
// If src has an attribute that is not in dst, it will be copied into dst.
//
// If src and dst have the same attribute and the attribute is mergeable and the
// attribute in dst is not marked with a "# keep" comment, values in the dst
// attribute not marked with a "# keep" comment will be dropped, and values from
// src will be copied in.
//
// If dst has an attribute not in src, and the attribute is mergeable and not
// marked with a "# keep" comment, values in the attribute not marked with
// a "# keep" comment will be dropped. If the attribute is empty afterward,
// it will be deleted.
//
// Merge errors are returned after all attributes have been processed. An
// attribute that could not be merged is left unchanged.
func MergeRules(src, dst *Rule, mergeable map[string]bool, filename string) error {
	if dst.ShouldKeep() {
		return nil
	}
	var errs []error

	// Process attributes that are in dst but not in src.
	for key, dstAttr := range dst.attrs {
		if _, ok := src.attrs[key]; ok || !mergeable[key] || ShouldKeep(dstAttr.expr) {
			continue
		}
		if mergedValue, err := mergeAttrValues(nil, &dstAttr); err != nil {
			start, end := dstAttr.expr.RHS.Span()
			errs = append(errs, fmt.Errorf("%s:%d.%d-%d.%d: could not merge expression: %w", filename, start.Line, start.LineRune, end.Line, end.LineRune, err))
		} else if mergedValue == nil {
			dst.DelAttr(key)
		} else {
			dst.SetAttr(key, mergedValue)
		}
	}

	// Merge attributes from src into dst.
	for key, srcAttr := range src.attrs {
		if dstAttr, ok := dst.attrs[key]; !ok {
			dst.SetAttr(key, srcAttr.expr.RHS)
		} else if mergeable[key] { // Defer the ShouldKeep check to mergeAttrValues
			if mergedValue, err := mergeAttrValues(&srcAttr, &dstAttr); err != nil {
				start, end := dstAttr.expr.RHS.Span()
				errs = append(errs, fmt.Errorf("%s:%d.%d-%d.%d: could not merge expression: %w", filename, start.Line, start.LineRune, end.Line, end.LineRune, err))
			} else if mergedValue == nil {
				dst.DelAttr(key)
			} else {
				dst.SetAttr(key, mergedValue)
			}
		}
	}

	dst.private = src.private
	return errors.Join(errs...)
}

func areScalarsAndEqual(x, y bzl.Expr) bool {
	if x, ok := x.(*bzl.LiteralExpr); ok {
		y, ok := y.(*bzl.LiteralExpr)
		if !ok {
			return false
		}
		return x.Token == y.Token
	}
	if x, ok := x.(*bzl.StringExpr); ok {
		y, ok := y.(*bzl.StringExpr)
		if !ok {
			return false
		}
		return x.Value == y.Value
	}
	if x, ok := x.(*bzl.Ident); ok {
		y, ok := y.(*bzl.Ident)
		if !ok {
			return false
		}
		return x.Name == y.Name
	}
	return false
}

// mergeAttrValues combines information from src and dst and returns a merged
// expression. dst may be modified during this process. The returned expression
// may be different from dst when a structural change is needed.
//
// The following kinds of expressions are recognized.
//
//   - nil
//   - strings (can only be merged with strings)
//   - lists of strings
//   - a call to select with a dict argument. The dict keys must be strings,
//     and the values must be lists of strings.
//   - a list of strings combined with a select call using +. The list must
//     be the left operand.
//   - a call to select whose keys are platform labels and whose values are
//     scalars, such as a platform-specific cgo attribute. The cases are
//     merged by key, and cases with a keep comment are preserved. A keep
//     comment on the select call or on its dict preserves the whole select.
//   - an attr value that implements the Merger interface.
//
// An error is returned if the expressions can't be merged, for example
// because they are not in one of the above formats.
func mergeAttrValues(srcAttr, dstAttr *attrValue) (bzl.Expr, error) {
	// Maintain a "noop" behavior when expression should be kept.
	var mergedScalarDst bzl.Expr
	if ShouldKeep(dstAttr.expr) {
		mergedScalarDst = dstAttr.expr.RHS
	}
	if ShouldKeep(dstAttr.expr.RHS) {
		return dstAttr.expr.RHS, nil
	}
	dst := dstAttr.expr.RHS
	if srcAttr == nil && (dst == nil || isScalar(dst)) {
		return mergedScalarDst, nil
	}
	if srcAttr == nil && isScalarSelect(dst) {
		if mergedScalarDst != nil || selectShouldKeep(dst) {
			return dst, nil
		}
		return mergeScalarSelect(nil, dst), nil
	}
	if srcAttr != nil && isScalar(srcAttr.expr.RHS) {
		// Check if the scalars are equal, in which case a keep comment is a noop.
		// For scalars however, the keep comment is attributed to the entire AssignExpr instead of the RHS Expr, so we must remove it from there.
		if areScalarsAndEqual(srcAttr.expr.RHS, dstAttr.expr.RHS) && RemoveNoopKeepComments {
			dstAttr.expr.Comments = removeKeep(dstAttr.expr)
		} else if mergedScalarDst != nil {
			return mergedScalarDst, nil
		}
		if selectShouldKeep(dst) {
			return dst, nil
		}
		// Kept cases of a platform select survive. The default case takes
		// the generated value.
		if isScalarSelect(dst) && hasKeepComment(dst) {
			return mergeScalarSelect(defaultOnlySelect(srcAttr.expr.RHS), dst), nil
		}
		return srcAttr.expr.RHS, nil
	}
	if srcAttr != nil && isScalarSelect(srcAttr.expr.RHS) {
		if mergedScalarDst != nil {
			if scalarSelectsEqual(srcAttr.expr.RHS, dst) && RemoveNoopKeepComments {
				dstAttr.expr.Comments = removeKeep(dstAttr.expr)
			} else {
				return mergedScalarDst, nil
			}
		}
		if selectShouldKeep(dst) {
			return dst, nil
		}
		if isScalarSelect(dst) {
			return mergeScalarSelect(srcAttr.expr.RHS, dst), nil
		}
		// Merge cannot match the cases of another select to platform keys,
		// so a keep comment anywhere in it keeps the whole select.
		if isSelectCall(dst) && hasKeepComment(dst) {
			return dst, nil
		}
		return srcAttr.expr.RHS, nil
	}

	// Check ShouldKeep here instead of the beginning of the function to allow possibility for removing keep comments above.
	if ShouldKeep(dstAttr.expr) {
		return mergedScalarDst, nil
	}

	if _, ok := dstAttr.val.(Merger); srcAttr == nil && ok {
		return nil, nil
	}

	if srcAttr != nil {
		if srcMerger, ok := srcAttr.val.(Merger); ok {
			return srcMerger.Merge(dst), nil
		}
	}
	var srcExprs platformStringsExprs
	var err error
	if srcAttr != nil {
		srcExprs, err = extractPlatformStringsExprs(srcAttr.expr.RHS)
		if err != nil {
			return nil, err
		}
	}

	dstExprs, err := extractPlatformStringsExprs(dst)
	if err != nil {
		return nil, err
	}
	mergedExprs, err := mergePlatformStringsExprs(srcExprs, dstExprs)
	if err != nil {
		return nil, err
	}
	return makePlatformStringsExpr(mergedExprs), nil
}

func mergePlatformStringsExprs(src, dst platformStringsExprs) (platformStringsExprs, error) {
	var ps platformStringsExprs
	var err error
	ps.generic = MergeList(src.generic, dst.generic)
	if ps.os, err = MergeDict(src.os, dst.os); err != nil {
		return platformStringsExprs{}, err
	}
	if ps.arch, err = MergeDict(src.arch, dst.arch); err != nil {
		return platformStringsExprs{}, err
	}
	if ps.platform, err = MergeDict(src.platform, dst.platform); err != nil {
		return platformStringsExprs{}, err
	}
	removeGenericStringsFromSelects(&ps)
	return ps, nil
}

// removeGenericStringsFromSelects removes strings that are in the generic
// list from the select dicts. A kept string on one side of a merge can
// otherwise end up in the list and in a select, and Bazel rejects the
// duplicate. The generic entry wins: a string lives in only one set, as in
// the expressions that Gazelle generates. A select is dropped when all of
// its lists become empty.
func removeGenericStringsFromSelects(ps *platformStringsExprs) {
	if ps.generic == nil {
		return
	}
	generic := make(map[string]bool)
	for _, e := range ps.generic.List {
		if s := stringValue(e); s != "" {
			generic[s] = true
		}
	}
	if len(generic) == 0 {
		return
	}
	ps.os = removeStringsFromDict(ps.os, generic)
	ps.arch = removeStringsFromDict(ps.arch, generic)
	ps.platform = removeStringsFromDict(ps.platform, generic)
}

// removeStringsFromDict returns a copy of dict without the strings in
// remove. Keys keep their order, and a key may keep an empty list. The
// result is nil when every list in it is empty. dict is not modified.
func removeStringsFromDict(dict *bzl.DictExpr, remove map[string]bool) *bzl.DictExpr {
	if dict == nil {
		return nil
	}
	changed := false
	allEmpty := true
	entries := make([]*bzl.KeyValueExpr, 0, len(dict.List))
	for _, kv := range dict.List {
		list, ok := kv.Value.(*bzl.ListExpr)
		if !ok {
			allEmpty = false
			entries = append(entries, kv)
			continue
		}
		kept := make([]bzl.Expr, 0, len(list.List))
		for _, e := range list.List {
			if remove[stringValue(e)] {
				continue
			}
			kept = append(kept, e)
		}
		if len(kept) > 0 {
			allEmpty = false
		}
		if len(kept) == len(list.List) {
			entries = append(entries, kv)
			continue
		}
		changed = true
		listCopy := *list
		listCopy.List = kept
		listCopy.ForceMultiLine = list.ForceMultiLine && len(kept) > 0
		kvCopy := *kv
		kvCopy.Value = &listCopy
		entries = append(entries, &kvCopy)
	}
	if !changed {
		return dict
	}
	if allEmpty {
		return nil
	}
	dictCopy := *dict
	dictCopy.List = entries
	return &dictCopy
}

// RemoveNoopKeepComments controls whether comments with "# keep" are removed when they are not needed.
var RemoveNoopKeepComments bool = false

// MergeList merges two bzl.ListExpr of strings. The lists are merged in the
// following way:
//
//   - If a string appears in both lists, it appears in the result.
//   - If a string appears in only src list, it appears in the result.
//   - If a string appears in only dst list, it is dropped from the result.
//   - If a string appears in neither list, it is dropped from the result.
//
// The result is nil if both lists are nil or empty.
//
// If the result is non-nil, it will have ForceMultiLine set if either of the
// input lists has ForceMultiLine set or if any of the strings in the result
// have a "# keep" comment.
func MergeList(srcExpr, dstExpr bzl.Expr) *bzl.ListExpr {
	src, isSrcLis := srcExpr.(*bzl.ListExpr)
	dst, isDstLis := dstExpr.(*bzl.ListExpr)
	if !isSrcLis && !isDstLis {
		return nil
	}
	if dst == nil {
		return src
	}
	if src == nil {
		src = &bzl.ListExpr{List: []bzl.Expr{}}
	}

	// Build a list of strings from the src list and keep matching strings
	// in the dst list. This preserves comments. Also keep anything with
	// a "# keep" comment, whether or not it's in the src list.
	srcSet := make(map[string]bool)
	for _, v := range src.List {
		if s := stringValue(v); s != "" {
			srcSet[s] = true
		}
	}

	var merged []bzl.Expr
	kept := make(map[string]bool)
	keepComment := false
	for _, v := range dst.List {
		s := stringValue(v)
		if keep := ShouldKeep(v); keep || srcSet[s] {
			if srcSet[s] && RemoveNoopKeepComments {
				*v.Comment() = removeKeep(v)
			} else {
				keepComment = keepComment || keep
			}
			merged = append(merged, v)
			if s != "" {
				kept[s] = true
			}
		}
	}

	// Add anything in the src list that wasn't kept.
	for _, v := range src.List {
		if s := stringValue(v); kept[s] {
			continue
		}
		merged = append(merged, v)
	}

	if len(merged) == 0 {
		return nil
	}
	return &bzl.ListExpr{
		List:           merged,
		ForceMultiLine: src.ForceMultiLine || dst.ForceMultiLine || keepComment,
	}
}

// MergeDict merges two bzl.DictExpr, src and dst, where the keys are strings
// and the values are lists of strings.
//
// If both src and dst are non-nil, the keys in src are merged into dst. If both
// src and dst have the same key, the values are merged using MergeList.
// If the same key is present in both src and dst, and the values are not compatible,
// an error is returned.
func MergeDict(srcExpr, dstExpr bzl.Expr) (*bzl.DictExpr, error) {
	src, isSrcDict := srcExpr.(*bzl.DictExpr)
	dst, isDstDict := dstExpr.(*bzl.DictExpr)
	if !isSrcDict && !isDstDict {
		return nil, fmt.Errorf("expected dict, got %s and %s", srcExpr, dstExpr)
	}
	if dst == nil {
		return src, nil
	}
	if src == nil {
		src = &bzl.DictExpr{List: []*bzl.KeyValueExpr{}}
	}

	var entries []*dictEntry
	entryMap := make(map[string]*dictEntry)

	for _, kv := range dst.List {
		k, v, err := dictEntryKeyValue(kv)
		if err != nil {
			return nil, err
		}
		if _, ok := entryMap[k]; ok {
			return nil, fmt.Errorf("dst dict contains more than one case named %q", k)
		}
		e := &dictEntry{key: k, dstValue: v}
		entries = append(entries, e)
		entryMap[k] = e
	}

	for _, kv := range src.List {
		k, v, err := dictEntryKeyValue(kv)
		if err != nil {
			return nil, err
		}
		e, ok := entryMap[k]
		if !ok {
			e = &dictEntry{key: k}
			entries = append(entries, e)
			entryMap[k] = e
		}
		e.srcValue = v
	}

	keys := make([]string, 0, len(entries))
	haveDefault := false
	for _, e := range entries {
		e.mergedValue = MergeList(e.srcValue, e.dstValue)
		if e.key == "//conditions:default" {
			// Keep the default case, even if it's empty.
			haveDefault = true
			if e.mergedValue == nil {
				e.mergedValue = &bzl.ListExpr{}
			}
		} else if e.mergedValue != nil {
			keys = append(keys, e.key)
		} else if e.srcValue != nil && len(e.srcValue.List) == 0 {
			// Keep explicit empty list.
			e.mergedValue = &bzl.ListExpr{}
			keys = append(keys, e.key)
		}
	}
	if len(keys) == 0 && (!haveDefault || len(entryMap["//conditions:default"].mergedValue.List) == 0) {
		return nil, nil
	}
	sort.Strings(keys)
	// Always put the default case last.
	if haveDefault {
		keys = append(keys, "//conditions:default")
	}

	mergedEntries := make([]*bzl.KeyValueExpr, len(keys))
	for i, k := range keys {
		e := entryMap[k]
		mergedEntries[i] = &bzl.KeyValueExpr{
			Key:   &bzl.StringExpr{Value: e.key},
			Value: e.mergedValue,
		}
	}

	return &bzl.DictExpr{List: mergedEntries, ForceMultiLine: true}, nil
}

type dictEntry struct {
	key                             string
	dstValue, srcValue, mergedValue *bzl.ListExpr
}

// SquashRules copies information from src into dst without discarding
// information in dst. SquashRules detects duplicate elements in lists and
// dictionaries, but it doesn't sort elements after squashing. If squashing
// fails because the expression is not understood, an error is returned,
// and neither rule is modified.
func SquashRules(src, dst *Rule, filename string) error {
	if dst.ShouldKeep() {
		return nil
	}

	for key, srcAttr := range src.attrs {
		srcValue := srcAttr.expr.RHS
		if dstAttr, ok := dst.attrs[key]; !ok {
			dst.SetAttr(key, srcValue)
		} else if !ShouldKeep(dstAttr.expr) {
			dstValue := dstAttr.expr.RHS
			if squashedValue, err := squashExprs(srcValue, dstValue); err != nil {
				start, end := dstValue.Span()
				return fmt.Errorf("%s:%d.%d-%d.%d: could not squash expression", filename, start.Line, start.LineRune, end.Line, end.LineRune)
			} else {
				dst.SetAttr(key, squashedValue)
			}
		}
	}
	dst.expr.Comment().Before = append(dst.expr.Comment().Before, src.expr.Comment().Before...)
	dst.expr.Comment().Suffix = append(dst.expr.Comment().Suffix, src.expr.Comment().Suffix...)
	dst.expr.Comment().After = append(dst.expr.Comment().After, src.expr.Comment().After...)
	return nil
}

func squashExprs(src, dst bzl.Expr) (bzl.Expr, error) {
	if ShouldKeep(dst) {
		return dst, nil
	}
	if isScalar(dst) || isScalarSelect(dst) {
		// may lose src, but they should always be the same.
		return dst, nil
	}
	srcExprs, err := extractPlatformStringsExprs(src)
	if err != nil {
		return nil, err
	}
	dstExprs, err := extractPlatformStringsExprs(dst)
	if err != nil {
		return nil, err
	}
	squashedExprs, err := squashPlatformStringsExprs(srcExprs, dstExprs)
	if err != nil {
		return nil, err
	}
	return makePlatformStringsExpr(squashedExprs), nil
}

// scalarSelectDict returns the dict argument of e if e is a select with
// scalar values, such as a platform-specific cgo attribute. Every key other
// than "//conditions:default" must be a platform label, as classified by
// extractPlatformStringsExprs. Merge does not manage other selects, so they
// keep their previous behavior.
func scalarSelectDict(e bzl.Expr) (*bzl.DictExpr, bool) {
	call, ok := e.(*bzl.CallExpr)
	if !ok || len(call.List) != 1 {
		return nil, false
	}
	ident, ok := call.X.(*bzl.Ident)
	if !ok || ident.Name != "select" {
		return nil, false
	}
	dict, ok := call.List[0].(*bzl.DictExpr)
	if !ok || len(dict.List) == 0 {
		return nil, false
	}
	for _, kv := range dict.List {
		key, ok := kv.Key.(*bzl.StringExpr)
		if !ok || !isScalar(kv.Value) {
			return nil, false
		}
		if key.Value == "//conditions:default" {
			continue
		}
		if _, err := platformKeyKindOf(key.Value); err != nil {
			return nil, false
		}
	}
	return dict, true
}

func isScalarSelect(e bzl.Expr) bool {
	_, ok := scalarSelectDict(e)
	return ok
}

// defaultOnlySelect returns a select whose only case is the default case,
// with value v. mergeScalarSelect uses it to merge a scalar into a select.
func defaultOnlySelect(v bzl.Expr) bzl.Expr {
	return &bzl.CallExpr{
		X: &bzl.Ident{Name: "select"},
		List: []bzl.Expr{&bzl.DictExpr{List: []*bzl.KeyValueExpr{{
			Key:   &bzl.StringExpr{Value: "//conditions:default"},
			Value: v,
		}}}},
	}
}

func isSelectCall(e bzl.Expr) bool {
	call, ok := e.(*bzl.CallExpr)
	if !ok {
		return false
	}
	ident, ok := call.X.(*bzl.Ident)
	return ok && ident.Name == "select"
}

// selectShouldKeep reports whether a keep comment applies to the whole
// select call e. The comment may be on the call, on its argument, or on the
// line that opens the dict. The parser attaches a comment written after
// "select({" to the first case of the dict, so the line number tells it
// apart from a keep comment on that case.
func selectShouldKeep(e bzl.Expr) bool {
	if !isSelectCall(e) {
		return false
	}
	call := e.(*bzl.CallExpr)
	if ShouldKeep(call) {
		return true
	}
	for _, arg := range call.List {
		if ShouldKeep(arg) {
			return true
		}
		dict, ok := arg.(*bzl.DictExpr)
		if !ok || len(dict.List) == 0 || dict.Start.Line == 0 {
			continue
		}
		for _, c := range dict.List[0].Comments.Before {
			if c.Start.Line == dict.Start.Line && isKeepComment(c) {
				return true
			}
		}
	}
	return false
}

// hasKeepComment reports whether e or any expression in it has a keep
// comment.
func hasKeepComment(e bzl.Expr) bool {
	found := false
	bzl.Walk(e, func(x bzl.Expr, _ []bzl.Expr) {
		found = found || ShouldKeep(x)
	})
	return found
}

func isKeptKeyValue(kv *bzl.KeyValueExpr) bool {
	return ShouldKeep(kv) || ShouldKeep(kv.Key) || ShouldKeep(kv.Value)
}

func scalarSelectsEqual(x, y bzl.Expr) bool {
	xd, ok := scalarSelectDict(x)
	if !ok {
		return false
	}
	yd, ok := scalarSelectDict(y)
	if !ok || len(xd.List) != len(yd.List) {
		return false
	}
	ym := make(map[string]bzl.Expr, len(yd.List))
	for _, kv := range yd.List {
		ym[kv.Key.(*bzl.StringExpr).Value] = kv.Value
	}
	for _, kv := range xd.List {
		yv, ok := ym[kv.Key.(*bzl.StringExpr).Value]
		if !ok || !areScalarsAndEqual(kv.Value, yv) {
			return false
		}
	}
	return true
}

func mergeScalarSelect(src, dst bzl.Expr) bzl.Expr {
	dstDict, _ := scalarSelectDict(dst)
	if dstDict == nil {
		return src
	}

	srcByKey := make(map[string]*bzl.KeyValueExpr)
	if srcDict, ok := scalarSelectDict(src); ok {
		for _, kv := range srcDict.List {
			srcByKey[kv.Key.(*bzl.StringExpr).Value] = kv
		}
	}

	mergedByKey := make(map[string]*bzl.KeyValueExpr)
	keptAny := false
	var dstDefault *bzl.KeyValueExpr
	for _, dstKV := range dstDict.List {
		k := dstKV.Key.(*bzl.StringExpr).Value
		if k == "//conditions:default" {
			dstDefault = dstKV
		}
		keep := isKeptKeyValue(dstKV)
		srcKV, inSrc := srcByKey[k]
		if !keep && !inSrc {
			continue
		}
		keptAny = keptAny || keep
		kvCopy := *dstKV
		if keep {
			if inSrc && areScalarsAndEqual(srcKV.Value, dstKV.Value) && RemoveNoopKeepComments {
				*kvCopy.Comment() = removeKeep(&kvCopy)
				*kvCopy.Key.Comment() = removeKeep(kvCopy.Key)
				*kvCopy.Value.Comment() = removeKeep(kvCopy.Value)
			}
		} else {
			kvCopy.Value = srcKV.Value
		}
		mergedByKey[k] = &kvCopy
	}

	for k, srcKV := range srcByKey {
		if _, exists := mergedByKey[k]; !exists {
			mergedByKey[k] = srcKV
		}
	}

	if src == nil && !keptAny {
		return nil
	}
	if _, hasDefault := mergedByKey["//conditions:default"]; !hasDefault && dstDefault != nil {
		mergedByKey["//conditions:default"] = dstDefault
	}
	if len(mergedByKey) == 0 {
		return nil
	}

	keys := make([]string, 0, len(mergedByKey))
	haveDefault := false
	for k := range mergedByKey {
		if k == "//conditions:default" {
			haveDefault = true
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if haveDefault {
		keys = append(keys, "//conditions:default")
	}

	args := make([]*bzl.KeyValueExpr, 0, len(keys))
	for _, k := range keys {
		args = append(args, mergedByKey[k])
	}
	callCopy := *dst.(*bzl.CallExpr)
	dictCopy := *dstDict
	dictCopy.List = args
	dictCopy.ForceMultiLine = true
	callCopy.List = []bzl.Expr{&dictCopy}
	return &callCopy
}

func squashPlatformStringsExprs(x, y platformStringsExprs) (platformStringsExprs, error) {
	var ps platformStringsExprs
	var err error
	if ps.generic, err = squashList(x.generic, y.generic); err != nil {
		return platformStringsExprs{}, err
	}
	if ps.os, err = squashDict(x.os, y.os); err != nil {
		return platformStringsExprs{}, err
	}
	if ps.arch, err = squashDict(x.arch, y.arch); err != nil {
		return platformStringsExprs{}, err
	}
	if ps.platform, err = squashDict(x.platform, y.platform); err != nil {
		return platformStringsExprs{}, err
	}
	return ps, nil
}

func squashList(x, y *bzl.ListExpr) (*bzl.ListExpr, error) {
	if x == nil {
		return y, nil
	}
	if y == nil {
		return x, nil
	}

	ls := makeListSquasher()
	for _, e := range x.List {
		s, ok := e.(*bzl.StringExpr)
		if !ok {
			return nil, errors.New("could not squash non-string")
		}
		ls.add(s)
	}
	for _, e := range y.List {
		s, ok := e.(*bzl.StringExpr)
		if !ok {
			return nil, errors.New("could not squash non-string")
		}
		ls.add(s)
	}
	squashed := ls.list()
	squashed.Comments.Before = append(x.Comments.Before, y.Comments.Before...)
	squashed.Comments.Suffix = append(x.Comments.Suffix, y.Comments.Suffix...)
	squashed.Comments.After = append(x.Comments.After, y.Comments.After...)
	return squashed, nil
}

func squashDict(x, y *bzl.DictExpr) (*bzl.DictExpr, error) {
	if x == nil {
		return y, nil
	}
	if y == nil {
		return x, nil
	}

	cases := make(map[string]*bzl.KeyValueExpr)
	addCase := func(e bzl.Expr) error {
		kv := e.(*bzl.KeyValueExpr)
		key, ok := kv.Key.(*bzl.StringExpr)
		if !ok {
			return errors.New("could not squash non-string dict key")
		}
		if _, ok := kv.Value.(*bzl.ListExpr); !ok {
			return errors.New("could not squash non-list dict value")
		}
		if c, ok := cases[key.Value]; ok {
			if sq, err := squashList(kv.Value.(*bzl.ListExpr), c.Value.(*bzl.ListExpr)); err != nil {
				return err
			} else {
				c.Value = sq
			}
		} else {
			kvCopy := *kv
			cases[key.Value] = &kvCopy
		}
		return nil
	}

	for _, e := range x.List {
		if err := addCase(e); err != nil {
			return nil, err
		}
	}
	for _, e := range y.List {
		if err := addCase(e); err != nil {
			return nil, err
		}
	}

	keys := make([]string, 0, len(cases))
	haveDefault := false
	for k := range cases {
		if k == "//conditions:default" {
			haveDefault = true
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if haveDefault {
		keys = append(keys, "//conditions:default") // must be last
	}

	squashed := *x
	squashed.Comments.Before = append(x.Comments.Before, y.Comments.Before...)
	squashed.Comments.Suffix = append(x.Comments.Suffix, y.Comments.Suffix...)
	squashed.Comments.After = append(x.Comments.After, y.Comments.After...)
	squashed.List = make([]*bzl.KeyValueExpr, 0, len(cases))
	for _, k := range keys {
		squashed.List = append(squashed.List, cases[k])
	}
	return &squashed, nil
}

// listSquasher builds a sorted, deduplicated list of string expressions. If
// a string expression is added multiple times, comments are consolidated.
// The original expressions are not modified.
type listSquasher struct {
	unique       map[string]*bzl.StringExpr
	seenComments map[elemComment]bool
}

type elemComment struct {
	elem, com string
}

func makeListSquasher() listSquasher {
	return listSquasher{
		unique:       make(map[string]*bzl.StringExpr),
		seenComments: make(map[elemComment]bool),
	}
}

func (ls *listSquasher) add(s *bzl.StringExpr) {
	sCopy, ok := ls.unique[s.Value]
	if !ok {
		// Make a copy of s. We may modify it when we consolidate comments from
		// duplicate strings. We don't want to modify the original in case this
		// function fails (due to a later failed pattern match).
		sCopy = new(bzl.StringExpr)
		*sCopy = *s
		sCopy.Comments.Before = make([]bzl.Comment, 0, len(s.Comments.Before))
		sCopy.Comments.Suffix = make([]bzl.Comment, 0, len(s.Comments.Suffix))
		ls.unique[s.Value] = sCopy
	}
	for _, c := range s.Comment().Before {
		if key := (elemComment{s.Value, c.Token}); !ls.seenComments[key] {
			sCopy.Comments.Before = append(sCopy.Comments.Before, c)
			ls.seenComments[key] = true
		}
	}
	for _, c := range s.Comment().Suffix {
		if key := (elemComment{s.Value, c.Token}); !ls.seenComments[key] {
			sCopy.Comments.Suffix = append(sCopy.Comments.Suffix, c)
			ls.seenComments[key] = true
		}
	}
}

func (ls *listSquasher) list() *bzl.ListExpr {
	sortedExprs := make([]bzl.Expr, 0, len(ls.unique))
	for _, e := range ls.unique {
		sortedExprs = append(sortedExprs, e)
	}
	sort.Slice(sortedExprs, func(i, j int) bool {
		return sortedExprs[i].(*bzl.StringExpr).Value < sortedExprs[j].(*bzl.StringExpr).Value
	})
	return &bzl.ListExpr{List: sortedExprs}
}

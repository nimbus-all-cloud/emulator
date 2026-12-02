package fidelity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
)

type diffOptions struct {
	ignored   map[string]bool
	unordered map[string]bool
	limit     int
}

func newDiffOptions(capture Capture) diffOptions {
	options := diffOptions{ignored: map[string]bool{}, unordered: map[string]bool{}, limit: 100}
	for _, pointer := range capture.IgnoreJSONPaths {
		options.ignored[pointer] = true
	}
	for _, pointer := range capture.UnorderedJSONPaths {
		options.unordered[pointer] = true
	}
	return options
}

func pointerEscape(value string) string {
	value = strings.ReplaceAll(value, "~", "~0")
	return strings.ReplaceAll(value, "/", "~1")
}

func (options diffOptions) isIgnored(pointer string) bool {
	for ignored := range options.ignored {
		if pointer == ignored || strings.HasPrefix(pointer, ignored+"/") {
			return true
		}
	}
	return false
}

func summarize(value any) any {
	switch typed := value.(type) {
	case string:
		if len(typed) > 512 {
			return typed[:512] + "…"
		}
		return typed
	case nil, bool, json.Number, float64:
		return typed
	default:
		raw, _ := json.Marshal(value)
		if len(raw) > 1024 {
			return string(raw[:1024]) + "…"
		}
		var result any
		_ = json.Unmarshal(raw, &result)
		return result
	}
}

func addDifference(result *[]Difference, options diffOptions, difference Difference) {
	if len(*result) >= options.limit || options.isIgnored(difference.Path) {
		return
	}
	difference.Expected = summarize(difference.Expected)
	difference.Actual = summarize(difference.Actual)
	*result = append(*result, difference)
}

func canonicalJSON(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func compareJSON(pointer string, expected, actual any, options diffOptions, result *[]Difference) {
	if len(*result) >= options.limit || options.isIgnored(pointer) {
		return
	}
	if options.unordered[pointer] {
		expectedArray, expectedOK := expected.([]any)
		actualArray, actualOK := actual.([]any)
		if !expectedOK || !actualOK {
			addDifference(result, options, Difference{Path: pointer, Kind: "changed", Expected: expected, Actual: actual})
			return
		}
		expectedValues := make([]string, len(expectedArray))
		actualValues := make([]string, len(actualArray))
		for index := range expectedArray {
			expectedValues[index] = canonicalJSON(expectedArray[index])
		}
		for index := range actualArray {
			actualValues[index] = canonicalJSON(actualArray[index])
		}
		sort.Strings(expectedValues)
		sort.Strings(actualValues)
		if !reflect.DeepEqual(expectedValues, actualValues) {
			addDifference(result, options, Difference{Path: pointer, Kind: "changed", Expected: expected, Actual: actual})
		}
		return
	}
	switch expectedTyped := expected.(type) {
	case map[string]any:
		actualTyped, ok := actual.(map[string]any)
		if !ok {
			addDifference(result, options, Difference{Path: pointer, Kind: "changed", Expected: expected, Actual: actual})
			return
		}
		keys := make([]string, 0, len(expectedTyped)+len(actualTyped))
		seen := map[string]bool{}
		for key := range expectedTyped {
			keys, seen[key] = append(keys, key), true
		}
		for key := range actualTyped {
			if !seen[key] {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			childPointer := pointer + "/" + pointerEscape(key)
			expectedChild, expectedPresent := expectedTyped[key]
			actualChild, actualPresent := actualTyped[key]
			switch {
			case !expectedPresent:
				addDifference(result, options, Difference{Path: childPointer, Kind: "unexpected", Actual: actualChild})
			case !actualPresent:
				addDifference(result, options, Difference{Path: childPointer, Kind: "missing", Expected: expectedChild})
			default:
				compareJSON(childPointer, expectedChild, actualChild, options, result)
			}
		}
	case []any:
		actualTyped, ok := actual.([]any)
		if !ok {
			addDifference(result, options, Difference{Path: pointer, Kind: "changed", Expected: expected, Actual: actual})
			return
		}
		maximum := len(expectedTyped)
		if len(actualTyped) > maximum {
			maximum = len(actualTyped)
		}
		for index := 0; index < maximum; index++ {
			childPointer := pointer + "/" + strconv.Itoa(index)
			switch {
			case index >= len(expectedTyped):
				addDifference(result, options, Difference{Path: childPointer, Kind: "unexpected", Actual: actualTyped[index]})
			case index >= len(actualTyped):
				addDifference(result, options, Difference{Path: childPointer, Kind: "missing", Expected: expectedTyped[index]})
			default:
				compareJSON(childPointer, expectedTyped[index], actualTyped[index], options, result)
			}
		}
	default:
		if canonicalJSON(expected) != canonicalJSON(actual) {
			addDifference(result, options, Difference{Path: pointer, Kind: "changed", Expected: expected, Actual: actual})
		}
	}
}

func decodeJSON(raw string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("multiple JSON values")
		}
		return nil, err
	}
	return value, nil
}

func normalizedText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.TrimSpace(value)
}

func comparePayload(expected, actual sanitize.Payload, capture Capture) []Difference {
	options := newDiffOptions(capture)
	result := []Difference{}
	if expected.Omitted || expected.Truncated {
		if expected.SHA256 != "" && expected.SHA256 != actual.SHA256 {
			addDifference(&result, options, Difference{Path: "/body/sha256", Kind: "changed", Expected: expected.SHA256, Actual: actual.SHA256})
		}
		return result
	}
	expectedJSON, expectedErr := decodeJSON(expected.Text)
	actualJSON, actualErr := decodeJSON(actual.Text)
	if expectedErr == nil && actualErr == nil {
		compareJSON("", expectedJSON, actualJSON, options, &result)
		return result
	}
	if normalizedText(expected.Text) != normalizedText(actual.Text) {
		addDifference(&result, options, Difference{Path: "/body", Kind: "changed", Expected: expected.Text, Actual: actual.Text})
	}
	return result
}

func compareInteraction(expected Interaction, actualStatus int, actualHeaders map[string][]string, actual sanitize.Payload, capture Capture) []Difference {
	options := newDiffOptions(capture)
	result := []Difference{}
	if expected.ResponseStatus != actualStatus {
		addDifference(&result, options, Difference{Path: "/status", Kind: "changed", Expected: expected.ResponseStatus, Actual: actualStatus})
	}
	keys := make([]string, 0, len(expected.ResponseHeaders))
	for key := range expected.ResponseHeaders {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		expectedValue := strings.Join(expected.ResponseHeaders[key], ",")
		actualValue := strings.Join(actualHeaders[key], ",")
		if expectedValue != actualValue {
			kind := "changed"
			if actualValue == "" {
				kind = "missing"
			}
			addDifference(&result, options, Difference{Path: "/headers/" + pointerEscape(key), Kind: kind, Expected: expectedValue, Actual: actualValue})
		}
	}
	for _, difference := range comparePayload(expected.Response, actual, capture) {
		addDifference(&result, options, difference)
	}
	return result
}

func payloadFromBytes(body []byte, contentType string) sanitize.Payload {
	return sanitize.PayloadBody(bytes.Clone(body), contentType)
}

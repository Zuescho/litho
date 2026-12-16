package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// httpClient is the default HTTP client for downloading VeraPDF
// profiles. The 30 s timeout caps how long the codegen step blocks
// when the upstream raw.githubusercontent.com host is slow or
// unreachable; the bare http.Get default has no timeout.
var httpClient = &http.Client{Timeout: 30 * time.Second}

// errGofmt signals that the generator produced syntactically invalid Go.
// main() catches this and writes the unformatted buffer to disk for
// debugging.
var errGofmt = errors.New("gofmt rejected generated source")

const (
	defaultRepo = "https://raw.githubusercontent.com/veraPDF/veraPDF-validation-profiles"
	defaultTag  = "integration"
)

type xmlProfile struct {
	XMLName xml.Name  `xml:"profile"`
	Flavour string    `xml:"flavour,attr"`
	Rules   []xmlRule `xml:"rules>rule"`
}

type xmlRule struct {
	Object      string    `xml:"object,attr"`
	ID          xmlRuleID `xml:"id"`
	Description string    `xml:"description"`
	Test        string    `xml:"test"`
	Error       xmlError  `xml:"error"`
}

// xmlError is a rule's error report: the message veraPDF prints for a
// failed check, and the expressions whose values fill its %1, %2...
type xmlError struct {
	Message   string   `xml:"message"`
	Arguments []string `xml:"arguments>argument"`
}

type xmlRuleID struct {
	Specification string `xml:"specification,attr"`
	Clause        string `xml:"clause,attr"`
	TestNumber    int    `xml:"testNumber,attr"`
}

type ruleKey struct {
	Specification string
	Clause        string
	TestNumber    int
}

type ruleData struct {
	Key         ruleKey
	Object      string
	Description string
	VarName     string
	// Message and Arguments are the rule's error message and argument
	// expressions, both empty when two profiles give the rule different
	// ones: a Rule shared by those profiles has no single message.
	Message   string
	Arguments []string

	messageConflict bool
	// flavourMessages are the message and arguments of each profile that
	// states the rule, in profile order: the generated table of a rule
	// whose profiles word it differently.
	flavourMessages []flavourMessage
}

// flavourMessage is the message and arguments one profile gives a rule.
type flavourMessage struct {
	Flavour   string
	Message   string
	Arguments []string
}

type profileEntry struct {
	Flavour  string
	FuncName string
	RuleKeys []ruleKey
}

// profileFiles defines the XML files to parse and their order.
var profileFiles = []struct {
	Path    string // relative to profiles dir (and raw URL path)
	Flavour string // expected flavour attribute
}{
	{"PDF_A/PDFA-1A.xml", "PDFA_1_A"},
	{"PDF_A/PDFA-1B.xml", "PDFA_1_B"},
	{"PDF_A/PDFA-2A.xml", "PDFA_2_A"},
	{"PDF_A/PDFA-2B.xml", "PDFA_2_B"},
	{"PDF_A/PDFA-2U.xml", "PDFA_2_U"},
	{"PDF_A/PDFA-3A.xml", "PDFA_3_A"},
	{"PDF_A/PDFA-3B.xml", "PDFA_3_B"},
	{"PDF_A/PDFA-3U.xml", "PDFA_3_U"},
	{"PDF_A/PDFA-4.xml", "PDFA_4"},
	{"PDF_A/PDFA-4E.xml", "PDFA_4_E"},
	{"PDF_A/PDFA-4F.xml", "PDFA_4_F"},
	{"PDF_UA/PDFUA-1.xml", "PDFUA_1"},
	{"PDF_UA/PDFUA-2.xml", "PDFUA_2"},
}

// iso32005ProfilePath is the standalone ISO/TS 32005 profile. It is not part
// of [profileFiles]: its rules do not become Rule vars in rules.go. Instead
// [generateISO32005] derives the Table 5 parent-child inclusion matrix from
// its test expressions into rules_iso32005.go. veraPDF's ua2 flavour validates
// the combined PDFUA-2-ISO32005.xml profile, which is exactly PDFUA-2.xml plus
// the "Table 5. *" rules of this file (the clause 1, 5.2 and 7.2 rules are
// excluded from the combination), so litho mirrors that pairing.
const iso32005ProfilePath = "PDF_UA/ISO-32005-Tagged.xml"

var flavourToFuncName = map[string]string{
	"PDFA_1_A": "PDFA1aRules",
	"PDFA_1_B": "PDFA1bRules",
	"PDFA_2_A": "PDFA2aRules",
	"PDFA_2_B": "PDFA2bRules",
	"PDFA_2_U": "PDFA2uRules",
	"PDFA_3_A": "PDFA3aRules",
	"PDFA_3_B": "PDFA3bRules",
	"PDFA_3_U": "PDFA3uRules",
	"PDFA_4":   "PDFA4Rules",
	"PDFA_4_E": "PDFA4eRules",
	"PDFA_4_F": "PDFA4fRules",
	"PDFUA_1":  "PDFUA1Rules",
	"PDFUA_2":  "PDFUA2Rules",
}

var whitespaceRE = regexp.MustCompile(`\s+`)

// maxMessageArguments is the most argument expressions a rule's error
// message may take: the size of the generated Rule.Arguments array, which
// keeps Rule comparable. The profiles use at most 6; a profile that uses
// more fails the generation rather than losing an argument.
const maxMessageArguments = 8

// errorOf returns r's error message and argument expressions, their
// whitespace collapsed as the description's is.
func errorOf(r xmlRule) (string, []string) {
	args := make([]string, 0, len(r.Error.Arguments))
	for _, a := range r.Error.Arguments {
		args = append(args, normalizeWhitespace(a))
	}
	return normalizeWhitespace(r.Error.Message), args
}

// argumentsLiteral returns the Go literal of args as a Rule.Arguments
// value, or "" for none.
func argumentsLiteral(args []string) string {
	if len(args) == 0 {
		return ""
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = strconv.Quote(a)
	}
	return "[maxMessageArguments]string{" + strings.Join(quoted, ", ") + "}"
}

func main() {
	download := flag.Bool("download", false, "download profiles from the VeraPDF GitHub repository before generating")
	tag := flag.String("tag", defaultTag, "Git ref (branch, tag, or commit) to download from")
	repo := flag.String("repo", defaultRepo, "base URL for raw profile downloads")
	flag.Parse()

	profilesDir := findProfilesDir()

	if *download {
		downloadProfiles(*repo, *tag, profilesDir)
	}

	allRules, profiles, err := parseProfiles(profilesDir)
	if err != nil {
		fatalf("%v", err)
	}

	formatted, err := generate(allRules, profiles)
	if err != nil {
		// Write the unformatted buffer to disk for debugging when gofmt
		// rejects the generated source.
		if errors.Is(err, errGofmt) && len(formatted) > 0 {
			if wErr := os.WriteFile("rules_gen_debug.go", formatted, 0o600); wErr != nil {
				fatalf("gofmt failed: %v (could not write debug file: %v)", err, wErr)
			}
			fatalf("gofmt failed: %v (unformatted output written to rules_gen_debug.go)", err)
		}
		fatalf("%v", err)
	}

	outPath := filepath.Join(findComplianceDir(), "rules.go")
	if err := os.WriteFile(outPath, formatted, 0o600); err != nil {
		fatalf("writing %s: %v", outPath, err)
	}

	fmt.Printf("Generated %s (%d rules, %d profiles)\n", outPath, len(allRules), len(profiles))

	isoOutPath := filepath.Join(findComplianceDir(), "rules_iso32005.go")
	pairCount, err := generateISO32005(filepath.Join(profilesDir, iso32005ProfilePath), isoOutPath)
	if err != nil {
		fatalf("%v", err)
	}
	fmt.Printf("Generated %s (%d Table 5 rules)\n", isoOutPath, pairCount)
}

// downloadProfiles fetches all 13 XML profiles plus the standalone
// ISO/TS 32005 profile from the VeraPDF repository.
func downloadProfiles(baseURL, tag, destDir string) {
	fmt.Printf("Downloading profiles from %s (ref: %s)\n", baseURL, tag)

	paths := make([]string, 0, len(profileFiles)+1)
	for _, pf := range profileFiles {
		paths = append(paths, pf.Path)
	}
	paths = append(paths, iso32005ProfilePath)

	for _, path := range paths {
		url := fmt.Sprintf("%s/%s/%s", baseURL, tag, path)
		destPath := filepath.Join(destDir, path)

		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			fatalf("creating directory for %s: %v", destPath, err)
		}

		resp, err := httpClient.Get(url) //nolint:gosec // URL is built from trusted constants + user flag
		if err != nil {
			fatalf("downloading %s: %v", url, err)
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			fatalf("downloading %s: HTTP %d", url, resp.StatusCode)
		}

		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			fatalf("reading response from %s: %v", url, err)
		}

		if err := os.WriteFile(destPath, data, 0o600); err != nil {
			fatalf("writing %s: %v", destPath, err)
		}

		fmt.Printf("  %s (%d bytes)\n", path, len(data))
	}

	fmt.Println("Download complete.")
}

// parseProfiles reads all XML profile files and collects rules. Errors
// from missing or malformed files are returned rather than printed,
// so callers (including tests) can react to them.
func parseProfiles(profilesDir string) (map[ruleKey]*ruleData, []profileEntry, error) {
	allRules := make(map[ruleKey]*ruleData)
	profiles := make([]profileEntry, 0, len(profileFiles))

	for _, pf := range profileFiles {
		path := filepath.Join(profilesDir, pf.Path)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", path, err)
		}

		var profile xmlProfile
		if err := xml.Unmarshal(data, &profile); err != nil {
			return nil, nil, fmt.Errorf("parsing %s: %w", path, err)
		}

		if profile.Flavour != pf.Flavour {
			return nil, nil, fmt.Errorf("%s: expected flavour %q, got %q", path, pf.Flavour, profile.Flavour)
		}

		funcName, ok := flavourToFuncName[profile.Flavour]
		if !ok {
			return nil, nil, fmt.Errorf("unknown flavour %q in %s", profile.Flavour, path)
		}

		entry := profileEntry{
			Flavour:  profile.Flavour,
			FuncName: funcName,
		}

		for _, r := range profile.Rules {
			key := ruleKey{
				Specification: r.ID.Specification,
				Clause:        r.ID.Clause,
				TestNumber:    r.ID.TestNumber,
			}

			desc := normalizeWhitespace(r.Description)
			msg, args := errorOf(r)

			if len(args) > maxMessageArguments {
				return nil, nil, fmt.Errorf("%s: rule %s has %d message arguments, more than %d", path, makeVarName(key), len(args), maxMessageArguments)
			}
			own := flavourMessage{Flavour: profile.Flavour, Message: msg, Arguments: args}
			if existing, ok := allRules[key]; ok {
				existing.flavourMessages = append(existing.flavourMessages, own)
				if existing.Object != r.Object {
					fmt.Fprintf(os.Stderr, "WARNING: rule %s has different objects: %q vs %q\n",
						existing.VarName, existing.Object, r.Object)
				}
				if !existing.messageConflict && (existing.Message != msg || !slices.Equal(existing.Arguments, args)) {
					existing.messageConflict = true
					existing.Message, existing.Arguments = "", nil
				}
			} else {
				allRules[key] = &ruleData{
					Key:             key,
					Object:          r.Object,
					Description:     desc,
					VarName:         makeVarName(key),
					Message:         msg,
					Arguments:       args,
					flavourMessages: []flavourMessage{own},
				}
			}

			entry.RuleKeys = append(entry.RuleKeys, key)
		}

		profiles = append(profiles, entry)
	}

	return allRules, profiles, nil
}

// generate produces the rules.go source from parsed profile data.
// On gofmt failure, it returns the unformatted buffer alongside [errGofmt]
// so the caller can persist it for debugging.
func generate(allRules map[ruleKey]*ruleData, profiles []profileEntry) ([]byte, error) {
	sortedRules := make([]*ruleData, 0, len(allRules))
	for _, r := range allRules {
		sortedRules = append(sortedRules, r)
	}
	sort.Slice(sortedRules, func(i, j int) bool {
		return sortedRules[i].VarName < sortedRules[j].VarName
	})

	var buf bytes.Buffer
	buf.WriteString("// Code generated by cmd/gen-rules; DO NOT EDIT.\n\n")
	buf.WriteString("package compliance\n\n")

	buf.WriteString("// Rule represents a single VeraPDF validation rule.\n")
	buf.WriteString("type Rule struct {\n")
	buf.WriteString("\t// Specification is the ISO standard identifier (e.g., \"ISO_19005_1\").\n")
	buf.WriteString("\tSpecification string\n\n")
	buf.WriteString("\t// Clause is the standard clause number (e.g., \"6.1.2\").\n")
	buf.WriteString("\tClause string\n\n")
	buf.WriteString("\t// TestNumber identifies the specific test within a clause.\n")
	buf.WriteString("\tTestNumber int\n\n")
	buf.WriteString("\t// Object is the VeraPDF object type (e.g., \"CosDocument\").\n")
	buf.WriteString("\tObject string\n\n")
	buf.WriteString("\t// Description is the normative requirement text from the ISO standard.\n")
	buf.WriteString("\tDescription string\n\n")
	buf.WriteString("\t// Message is the error message of the veraPDF profile the rule comes\n")
	buf.WriteString("\t// from: what a failing object did wrong, with %1, %2... standing for\n")
	buf.WriteString("\t// the values of Arguments. It is empty when the profiles that share the\n")
	buf.WriteString("\t// rule give it different messages: [flavourMessages] then holds each\n")
	buf.WriteString("\t// profile's.\n")
	buf.WriteString("\tMessage string\n\n")
	buf.WriteString("\t// Arguments are the profile's expressions whose values fill Message's\n")
	buf.WriteString("\t// %1, %2..., in order, the unused entries empty.\n")
	buf.WriteString("\tArguments [maxMessageArguments]string\n")
	buf.WriteString("}\n\n")
	buf.WriteString("// maxMessageArguments is the size of [Rule.Arguments].\n")
	fmt.Fprintf(&buf, "const maxMessageArguments = %d\n\n", maxMessageArguments)

	buf.WriteString("var (\n")

	for _, r := range sortedRules {
		fmt.Fprintf(&buf, "\t%s = Rule{\n", r.VarName)
		fmt.Fprintf(&buf, "\t\tSpecification: %q,\n", r.Key.Specification)
		fmt.Fprintf(&buf, "\t\tClause:        %q,\n", r.Key.Clause)
		fmt.Fprintf(&buf, "\t\tTestNumber:    %d,\n", r.Key.TestNumber)
		fmt.Fprintf(&buf, "\t\tObject:        %q,\n", r.Object)
		fmt.Fprintf(&buf, "\t\tDescription:   %q,\n", r.Description)
		if r.Message != "" {
			fmt.Fprintf(&buf, "\t\tMessage: %q,\n", r.Message)
		}
		if lit := argumentsLiteral(r.Arguments); lit != "" {
			fmt.Fprintf(&buf, "\t\tArguments: %s,\n", lit)
		}
		buf.WriteString("\t}\n\n")
	}

	buf.WriteString(")\n\n")

	buf.WriteString("// flavourMessage is the message and arguments one profile gives a rule,\n")
	buf.WriteString("// as [Rule.Message] and [Rule.Arguments] give those every profile shares.\n")
	buf.WriteString("type flavourMessage struct {\n")
	buf.WriteString("\tMessage   string\n")
	buf.WriteString("\tArguments [maxMessageArguments]string\n")
	buf.WriteString("}\n\n")
	buf.WriteString("// flavourMessages holds, for each rule whose profiles give it different\n")
	buf.WriteString("// messages, the message of each profile, keyed by the profile's name.\n")
	buf.WriteString("var flavourMessages = map[Rule]map[string]flavourMessage{\n")
	for _, r := range sortedRules {
		if !r.messageConflict {
			continue
		}
		fmt.Fprintf(&buf, "\t%s: {\n", r.VarName)
		for _, fm := range r.flavourMessages {
			fmt.Fprintf(&buf, "\t\t%q: {Message: %q", flavourLabel(fm.Flavour), fm.Message)
			if lit := argumentsLiteral(fm.Arguments); lit != "" {
				fmt.Fprintf(&buf, ", Arguments: %s", lit)
			}
			buf.WriteString("},\n")
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n\n")

	for _, p := range profiles {
		fmt.Fprintf(&buf, "// %s returns the rule set for %s (%d rules).\n", p.FuncName, flavourLabel(p.Flavour), len(p.RuleKeys))
		fmt.Fprintf(&buf, "func %s() []Rule {\n", p.FuncName)
		buf.WriteString("\treturn []Rule{\n")
		for _, key := range p.RuleKeys {
			r := allRules[key]
			fmt.Fprintf(&buf, "\t\t%s,\n", r.VarName)
		}
		buf.WriteString("\t}\n")
		buf.WriteString("}\n\n")
	}

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return buf.Bytes(), fmt.Errorf("%w: %v", errGofmt, err)
	}
	return formatted, nil
}

func makeVarName(key ruleKey) string {
	spec := strings.TrimPrefix(key.Specification, "ISO_")
	clause := strings.ReplaceAll(key.Clause, ".", "_")
	return fmt.Sprintf("Rule_%s_%s_t%02d", spec, clause, key.TestNumber)
}

func normalizeWhitespace(s string) string {
	return strings.TrimSpace(whitespaceRE.ReplaceAllString(s, " "))
}

func flavourLabel(flavour string) string {
	labels := map[string]string{
		"PDFA_1_A": "PDF/A-1a", "PDFA_1_B": "PDF/A-1b",
		"PDFA_2_A": "PDF/A-2a", "PDFA_2_B": "PDF/A-2b", "PDFA_2_U": "PDF/A-2u",
		"PDFA_3_A": "PDF/A-3a", "PDFA_3_B": "PDF/A-3b", "PDFA_3_U": "PDF/A-3u",
		"PDFA_4": "PDF/A-4", "PDFA_4_E": "PDF/A-4e", "PDFA_4_F": "PDF/A-4f",
		"PDFUA_1": "PDF/UA-1", "PDFUA_2": "PDF/UA-2",
	}
	if l, ok := labels[flavour]; ok {
		return l
	}
	return flavour
}

func findProfilesDir() string {
	for _, c := range []string{"profiles", "pkg/internal/compliance/profiles"} {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c
		}
	}
	fatalf("cannot find profiles directory; run from repo root or pkg/internal/compliance/")
	return ""
}

func findComplianceDir() string {
	for _, c := range []string{".", "pkg/internal/compliance"} {
		if _, err := os.Stat(filepath.Join(c, "check.go")); err == nil {
			return c
		}
	}
	fatalf("cannot find compliance package directory")
	return ""
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gen-rules: "+format+"\n", args...)
	os.Exit(1)
}

// iso32005Entry is one Table 5 parent-child inclusion rule of the ISO/TS
// 32005 profile, with the shape its test expression was classified into.
type iso32005Entry struct {
	Clause      string // verbatim, e.g. "Table 5. Annot-Document"
	TestNumber  int
	Object      string
	Description string
	Message     string
	Arguments   []string
	Kind        string // forbiddenParent, forbiddenParentHn, kidZeroUnlessGrouping, kidMaxOne, kidMaxOneIfGrouping, kidZeroUnlessGroupingHn, kidExactlyOne, noContent
	Parent      string // standard type from the clause's "Parent-Child" pair ("Hn" for numbered headings)
	Child       string // "" for noContent; "Hn" for numbered headings; "content" for content rules
}

// iso32005ShapeRes classifies a Table 5 test expression into one of the eight
// mechanical shapes the ISO/TS 32005 profile uses. Anything else is
// reported and skipped so a profile update cannot silently emit a wrong
// check.
var iso32005ShapeRes = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"forbiddenParent", regexp.MustCompile(`^parentStandardType != '([^']+)'$`)},
	{"forbiddenParentHn", regexp.MustCompile(`^/\^H\[1-9\]\[0-9\]\*\$/\.test\(parentStandardType\) == false$`)},
	{"kidZeroUnlessGrouping", regexp.MustCompile(`^isGrouping == true \|\| kidsStandardTypes\.split\('&'\)\.filter\(elem => elem == '([^']+)'\)\.length == 0$`)},
	{"kidMaxOne", regexp.MustCompile(`^kidsStandardTypes\.split\('&'\)\.filter\(elem => elem == '([^']+)'\)\.length <= 1$`)},
	{"kidMaxOneIfGrouping", regexp.MustCompile(`^isGrouping == false \|\| kidsStandardTypes\.split\('&'\)\.filter\(elem => elem == '([^']+)'\)\.length <= 1$`)},
	{"kidZeroUnlessGroupingHn", regexp.MustCompile(`^isGrouping == true \|\| kidsStandardTypes\.split\('&'\)\.filter\(elem => /\^H\[1-9\]\[0-9\]\*\$/\.test\(elem\)\)\.length == 0$`)},
	{"kidExactlyOne", regexp.MustCompile(`^kidsStandardTypes\.split\('&'\)\.filter\(elem => elem == '([^']+)'\)\.length == 1$`)},
	{"noContent", regexp.MustCompile(`^hasContentItems == false$`)},
}

// generateISO32005 parses the standalone ISO/TS 32005 profile and emits
// rules_iso32005.go: the Table 5 parent-child inclusion entries as one
// sorted table the PDF/UA-2 structure walk consumes. Returns the entry
// count.
func generateISO32005(profilePath, outPath string) (int, error) {
	data, err := os.ReadFile(profilePath) //nolint:gosec // path is repo-internal
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", profilePath, err)
	}
	var profile xmlProfile
	if err := xml.Unmarshal(data, &profile); err != nil {
		return 0, fmt.Errorf("parsing %s: %w", profilePath, err)
	}

	var entries []iso32005Entry
	skipped := 0
	for _, r := range profile.Rules {
		if !strings.HasPrefix(r.ID.Clause, "Table 5. ") {
			continue // clause 1 / 5.2 / 7.2 rules are covered elsewhere
		}
		pair := strings.TrimPrefix(r.ID.Clause, "Table 5. ")
		dash := strings.LastIndex(pair, "-")
		if dash < 0 {
			skipped++
			continue
		}
		parent, child := pair[:dash], pair[dash+1:]
		test := strings.Join(strings.Fields(r.Test), " ")

		kind := ""
		for _, sh := range iso32005ShapeRes {
			if m := sh.re.FindStringSubmatch(test); m != nil {
				kind = sh.kind
				break
			}
		}
		if kind == "" {
			fmt.Printf("  iso32005: unrecognized test shape for %q: %s\n", r.ID.Clause, test)
			skipped++
			continue
		}
		msg, args := errorOf(r)
		if len(args) > maxMessageArguments {
			return 0, fmt.Errorf("%s: rule %q has %d message arguments, more than %d", profilePath, r.ID.Clause, len(args), maxMessageArguments)
		}
		entries = append(entries, iso32005Entry{
			Message:     msg,
			Arguments:   args,
			Clause:      r.ID.Clause,
			TestNumber:  r.ID.TestNumber,
			Object:      r.Object,
			Description: strings.Join(strings.Fields(r.Description), " "),
			Kind:        kind,
			Parent:      parent,
			Child:       child,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Clause != entries[j].Clause {
			return entries[i].Clause < entries[j].Clause
		}
		return entries[i].TestNumber < entries[j].TestNumber
	})

	var buf bytes.Buffer
	buf.WriteString("// Code generated by cmd/gen-rules. DO NOT EDIT.\n")
	buf.WriteString("//\n")
	buf.WriteString("// ISO/TS 32005 Table 5 structure-type inclusion entries, derived from\n")
	buf.WriteString("// the veraPDF profile PDF_UA/ISO-32005-Tagged.xml. veraPDF's ua2\n")
	buf.WriteString("// flavour validates PDFUA-2-ISO32005.xml, which is PDFUA-2.xml plus\n")
	buf.WriteString("// these rules, so litho mirrors that pairing for PDF/UA-2 runs.\n\n")
	buf.WriteString("package compliance\n\n")
	buf.WriteString("// iso32005Entry is one Table 5 rule: a parent-child inclusion\n")
	buf.WriteString("// constraint (or content-item prohibition) plus the Rule it emits.\n")
	buf.WriteString("type iso32005Entry struct {\n")
	buf.WriteString("\tKind   string\n")
	buf.WriteString("\tParent string\n")
	buf.WriteString("\tChild  string\n")
	buf.WriteString("\tRule   Rule\n") //nolint:dupword // Emitted Go: the field is named Rule and its type is Rule.
	buf.WriteString("}\n\n")
	buf.WriteString("var iso32005Entries = []iso32005Entry{\n")
	for _, e := range entries {
		extra := ""
		if e.Message != "" {
			extra += fmt.Sprintf(", Message: %q", e.Message)
		}
		if lit := argumentsLiteral(e.Arguments); lit != "" {
			extra += ", Arguments: " + lit
		}
		fmt.Fprintf(&buf, "\t{Kind: %q, Parent: %q, Child: %q, Rule: Rule{Specification: %q, Clause: %q, TestNumber: %d, Object: %q, Description: %q%s}},\n",
			e.Kind, e.Parent, e.Child, "ISO_32005", e.Clause, e.TestNumber, e.Object, e.Description, extra)
	}
	buf.WriteString("}\n")

	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil { //nolint:gosec // generated source file
		return 0, fmt.Errorf("writing %s: %w", outPath, err)
	}
	if skipped > 0 {
		fmt.Printf("  iso32005: skipped %d rules (unparsed shapes)\n", skipped)
	}
	return len(entries), nil
}

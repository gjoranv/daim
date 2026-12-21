package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// flattenSpace joins wrapped skill prose into one line, so a phrase check is
// not decided by where a sentence happens to break.
func flattenSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestTriageStubTemplateIsPortable keeps the skill's generated-stub contract
// concrete. The workflow is authored in Markdown, so this test guards the
// shipped template rather than a nonexistent code generator.
func TestTriageStubTemplateIsPortable(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "daim-triage", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const start = "The usual stub has no browser link:\n\n```md\n"
	const end = "\n```\n\nThe original `name`"
	text := string(data)
	begin := strings.Index(text, start)
	if begin < 0 {
		t.Fatal("portable stub template is missing")
	}
	stub := text[begin+len(start):]
	finish := strings.Index(stub, end)
	if finish < 0 {
		t.Fatal("portable stub template is not closed")
	}
	stub = stub[:finish]

	for _, want := range []string{
		"name: Original name",
		"description: Original one-line description.",
		"metadata:\n  node_type: memory\n  type: gotcha\n",
		"superseded-by: <source>:network/retry-budget.md",
		"[<source>:network/retry-budget.md](file:///bundle/network/retry%20budget.md)",
	} {
		if !strings.Contains(stub, want) {
			t.Errorf("stub template missing %q:\n%s", want, stub)
		}
	}
	// The runtime that owns the staging store nests `type` under `metadata:`.
	// A top-level `type` in the example would teach the sweep to rewrite the
	// store's own schema, so the only top-level field the stub adds is the
	// lifecycle one.
	if strings.Contains(stub, "\ntype:") {
		t.Errorf("stub template lifts `type` to the top level, changing the staging schema:\n%s", stub)
	}
	if got := strings.Count(stub, "]("); got != 1 {
		t.Errorf("stub template has %d Markdown links, want one local link and no browser link:\n%s", got, stub)
	}
}

// TestSkillCrossReferencesResolve keeps the caller skills honest about what they
// defer to. Triage and promote reuse capture's steps by naming a capture heading
// in quotes, so a renamed or removed heading would leave a dangling reference
// that no runtime reports. The check is structural: it does not care how the
// surrounding sentence reads.
func TestSkillCrossReferencesResolve(t *testing.T) {
	checkSkillCrossReferences(t, filepath.Join("..", "..", "skills"))
}

func checkSkillCrossReferences(t *testing.T, skillsDir string) {
	t.Helper()
	capture, err := os.ReadFile(filepath.Join(skillsDir, "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	headings := map[string]bool{}
	numbered := regexp.MustCompile(`^\d+\. `)
	for _, line := range strings.Split(string(capture), "\n") {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		h := strings.TrimLeft(line, "#")
		h = strings.TrimSpace(numbered.ReplaceAllString(strings.TrimSpace(h), ""))
		// A flow heading carries an italic question after an em dash; the
		// reference names only the step.
		if i := strings.Index(h, " — "); i >= 0 {
			h = h[:i]
		}
		headings[h] = true
	}

	reference := regexp.MustCompile("`/daim-capture`'s \"([^\"]+)\"")
	for _, caller := range []string{"daim-triage", "daim-promote"} {
		data, err := os.ReadFile(filepath.Join(skillsDir, caller, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		refs := reference.FindAllStringSubmatch(string(data), -1)
		if len(refs) == 0 {
			t.Errorf("%s names no capture heading; it is expected to defer to capture by heading", caller)
		}
		for _, m := range refs {
			if !headings[m[1]] {
				t.Errorf("%s refers to capture heading %q, which does not exist", caller, m[1])
			}
		}
	}
}

// TestCaptureAppliesRetrievalValueAfterReconciliation pins where the eligibility
// bar lives and when the capture skill applies it. The taxonomy owns the rule
// and its criteria; the skill names it by heading and applies it after the
// reconciliation sweep and proposed heals, to the remaining new-entry
// candidates only, so a small finding can still heal an existing entry. A
// missing taxonomy is a hard stop, never a fallback to the skill's own notion.
func TestCaptureAppliesRetrievalValueAfterReconciliation(t *testing.T) {
	root := filepath.Join("..", "..")
	taxonomy, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "templates", "routing-taxonomy.md"))
	if err != nil {
		t.Fatal(err)
	}
	const rule = "**Retrieval value.**"
	if !strings.Contains(string(taxonomy), rule) {
		t.Fatalf("taxonomy template has no %s rule", rule)
	}

	capture, err := os.ReadFile(filepath.Join(root, "skills", "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(capture))

	const reference = "taxonomy's \"Retrieval value\" rule"
	step1 := strings.Index(text, "### 1. Routing taxonomy")
	step3 := strings.Index(text, "### 3. Reconciliation sweep")
	step4 := strings.Index(text, "### 4. Draft")
	if step1 < 0 || step3 < 0 || step4 < 0 || !(step1 < step3 && step3 < step4) {
		t.Fatal("capture flow steps 1, 3, and 4 are missing or out of order")
	}

	// Hard stop on a missing taxonomy, in the routing step.
	if !strings.Contains(text[step1:step3], "cannot be found or read, stop") {
		t.Errorf("routing step does not stop on a missing or unreadable taxonomy")
	}

	// The rule is applied inside the reconciliation step, after its last heal
	// bullet, and not earlier.
	first := strings.Index(text, reference)
	if first < 0 {
		t.Fatalf("capture never applies the %s", reference)
	}
	if first < step3 {
		t.Errorf("capture applies the retrieval-value rule before the reconciliation sweep")
	}
	applied := strings.Index(text[step3:step4], "After reconciliation and proposed heals, internally apply the "+reference)
	if applied < 0 {
		t.Errorf("reconciliation step does not apply the retrieval-value rule after reconciliation and proposed heals")
	}
	lastHeal := strings.LastIndex(text[step3:step4], "fix them at the source.")
	if lastHeal < 0 || applied < lastHeal {
		t.Errorf("retrieval-value rule is applied before the heal bullets end")
	}
	if !strings.Contains(text[step3:step4], "stop without confirmation") {
		t.Errorf("reconciliation step does not end a no-entry run without confirmation")
	}
	// The rule is internal: it is named at the gate and nowhere later, so the
	// proposal instructions never expose it to the operator.
	if n := strings.Count(text, reference); n != 1 {
		t.Errorf("capture names the retrieval-value rule %d times; it belongs at the post-reconciliation gate only", n)
	}
	if strings.Contains(text[step4:], "Retrieval value") {
		t.Errorf("capture mentions retrieval value after the reconciliation step, in drafting or proposal instructions")
	}

	// The skill names the rule but does not restate its criteria.
	for _, criterion := range []string{
		"act differently after reading the answer",
		"ask a concrete question",
	} {
		if strings.Contains(text, criterion) {
			t.Errorf("capture restates the taxonomy's criterion %q; it should only reference the rule", criterion)
		}
	}
}

// TestCommonPRBodyTemplateIsShared pins the one body every common-bundle PR
// carries. The reviewer reads it where they need it, so it must hold the two
// questions that decide the review, the statement that the evidence check is
// done, and a verified-list example that keeps the PR author's event beside the
// reviewer's. The template is a file the agent copies into the PR, and promote
// points at the same file rather than carrying a copy.
func TestCommonPRBodyTemplateIsShared(t *testing.T) {
	root := filepath.Join("..", "..", "skills")
	const asset = "assets/pr-body.md"
	body, err := os.ReadFile(filepath.Join(root, "daim-capture", asset))
	if err != nil {
		t.Fatal(err)
	}
	template := flattenSpace(string(body))

	// The template carries its own copy rule in a leading comment, so neither
	// caller restates it and the rule cannot drift between them.
	comment, rest, ok := strings.Cut(template, "-->")
	if !strings.HasPrefix(template, "<!--") || !ok {
		t.Fatal("PR body template does not open with a comment carrying its copy rule")
	}
	for _, want := range []string{"Fill in the Entries list", "delete this comment", "change nothing under \"For the reviewer\""} {
		if !strings.Contains(comment, want) {
			t.Errorf("PR body template comment lacks %q", want)
		}
	}
	if strings.Contains(rest, "<!--") {
		t.Error("PR body template has a comment outside its leading copy rule")
	}

	for _, want := range []string{
		"## Entries",
		"## For the reviewer",
		"Should this become shared team memory?",
		"Is it clear and useful to a teammate who lacks the original context?",
		"The PR author should already have checked each entry against its evidence",
		"the author re-verifies the final version before merge",
		"- { by: human:<author-id>,",
		"- { by: human:<your-id>,",
		"Approval or merge alone records no verification.",
	} {
		if !strings.Contains(template, want) {
			t.Errorf("PR body template lacks %q", want)
		}
	}
	author := strings.Index(template, "human:<author-id>")
	reviewer := strings.Index(template, "human:<your-id>")
	if author < 0 || reviewer < 0 || author > reviewer {
		t.Errorf("verified example must list the author's event before the reviewer's")
	}

	// Both PR paths write this body: capture's direct-common step and promote,
	// each naming the file by a path that resolves from its own directory, and
	// each sending the filled copy with the create command. `--web` alone opens
	// an empty form, so the body must ride along as --body-file on that path
	// too.
	const create = "`gh pr create --web --title <title> --body-file <file>`"
	capture, err := os.ReadFile(filepath.Join(root, "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The direct-common procedure, with its PR step, lives in a reference file
	// that capture loads only for that route.
	direct, err := os.ReadFile(filepath.Join(root, "daim-capture", "references", "direct-common.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(capture) + "\n" + string(direct))
	if !strings.Contains(text, "copy the PR body template (`"+asset+"` in this skill's directory) to a scratch file and follow its leading comment, which you delete.") {
		t.Errorf("capture's direct-common PR step does not copy %s and follow its comment", asset)
	}
	promote, err := os.ReadFile(filepath.Join(root, "daim-promote", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	promoteText := flattenSpace(string(promote))
	if !strings.Contains(promoteText, "`/daim-capture`'s PR body template (`../daim-capture/"+asset+"`): copy it to a scratch file and follow its leading comment, which you delete.") {
		t.Errorf("promote does not write its PR body from capture's template file")
	}
	for name, skill := range map[string]string{"capture": text, "promote": promoteText} {
		if !strings.Contains(skill, create) {
			t.Errorf("%s does not send the filled body with the browser create command %s", name, create)
		}
		if strings.Contains(skill, "`gh pr create --web`") {
			t.Errorf("%s still opens the browser form without a body", name)
		}
	}
	for _, skill := range []string{string(capture), string(promote)} {
		if strings.Contains(skill, "Should this become shared team memory?") {
			t.Errorf("a skill body carries a copy of the PR body; the file is the only copy")
		}
	}
}

// TestPromoteJudgesLinksAgainstTheBatch pins the rule that keeps a mutually
// linked pair promotable: a personal in-body link is judged against the common
// bundle plus the batch, co-promotion is preferred over substitution when the
// linked entry is promotable, and links between batch members are rewritten as
// part of the move. Without it two otherwise team-ready entries can park on
// each other indefinitely.
func TestPromoteJudgesLinksAgainstTheBatch(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "daim-promote", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(data))
	begin := strings.Index(text, "**Link-blocked (a personal in-body link).**")
	if begin < 0 {
		t.Fatal("promote has no link-blocked rule")
	}
	rule := text[begin:]
	if end := strings.Index(rule, "A common entry must never link to a personal repo"); end >= 0 {
		rule = rule[:end]
	}

	for _, want := range []string{
		"common bundle **plus this batch**",
		"block neither and go together",
		"resolved destination path",
		"still resolves to the intended common entry",
		"URL into the personal repository",
	} {
		if !strings.Contains(rule, want) {
			t.Errorf("link-blocked rule lacks %q", want)
		}
	}
	promote := strings.Index(rule, "**Promote the referenced entry in the same batch**")
	substitute := strings.Index(rule, "**Substitute**")
	park := strings.Index(rule, "**Park until the dependency lands**")
	if promote < 0 || substitute < 0 || park < 0 || !(promote < substitute && substitute < park) {
		t.Errorf("link-blocked outcomes must run co-promote, substitute, park, in that order of preference")
	}
}

// TestCaptureLinksDraftsByContractRule pins where linking policy lives and when
// capture applies it. The format spec owns the rule for when one entry links
// another; capture runs a cross-draft pass after all entries are drafted and
// before verification, because the reconciliation sweep only meets one draft
// at a time and two entries born together would otherwise never link.
func TestCaptureLinksDraftsByContractRule(t *testing.T) {
	root := filepath.Join("..", "..")
	contract, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "templates", "index-contract.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contract), "**Link what a reader needs.**") {
		t.Fatal("format spec template has no linking rule")
	}

	capture, err := os.ReadFile(filepath.Join(root, "skills", "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(capture))
	const reference = "format spec's \"Link what a reader needs\" rule"
	step4 := strings.Index(text, "### 4. Draft")
	step5 := strings.Index(text, "### 5. Verify the draft")
	if step4 < 0 || step5 < 0 || step4 > step5 {
		t.Fatal("capture flow steps 4 and 5 are missing or out of order")
	}
	pass := strings.Index(text[step4:step5], "**Cross-draft pass.**")
	if pass < 0 {
		t.Fatal("drafting step has no cross-draft pass before verification")
	}
	if !strings.Contains(text[step4+pass:step5], reference) {
		t.Errorf("cross-draft pass does not apply the %s", reference)
	}
	selfCheck := strings.Index(text, "state per entry how it passes this self-check:")
	if selfCheck < 0 || !strings.Contains(text[selfCheck:], "- **Links**: the links the "+reference) {
		t.Errorf("proposal self-check has no links line naming the %s", reference)
	}
	// The criteria stay in the format spec: both when a link is required and
	// what a link may carry.
	for _, criterion := range []string{
		"prerequisite, exception, contrast, or companion procedure",
		"must not restate knowledge the target owns",
		"say why the target matters",
		"relatedness alone",
	} {
		if strings.Contains(text, criterion) {
			t.Errorf("capture restates the format spec's linking criterion %q; it should only reference the rule", criterion)
		}
	}

	// The same split holds for figures: the format spec says which numbers an
	// entry may carry, and capture checks each number the tripwire surfaces
	// against that rule by name, inside the verification step.
	if !strings.Contains(string(contract), "**Figures that drift.**") {
		t.Fatal("format spec template has no rule on figures that drift")
	}
	const figures = "format spec's \"Figures that drift\" rule"
	verify := strings.Index(text, "### 5. Verify the draft")
	propose := strings.Index(text, "### 6. Propose and confirm")
	if verify < 0 || propose < 0 || verify > propose {
		t.Fatal("capture flow steps 5 and 6 are missing or out of order")
	}
	if !strings.Contains(text[verify:propose], figures) {
		t.Errorf("verification step does not check numbers against the %s", figures)
	}
	if strings.Contains(text, "describes moving state") {
		t.Errorf("capture restates the format spec's figures criterion; it should only reference the rule")
	}
}

// TestCaptureOffersDirectCommonByTaxonomyRule pins that the route to the common
// bundle is evaluated for every entry against the taxonomy's rule and shown in
// the proposal, rather than left to the agent's initiative. The operator can
// only choose a route the proposal offers, and the taxonomy owns the criteria.
func TestCaptureOffersDirectCommonByTaxonomyRule(t *testing.T) {
	root := filepath.Join("..", "..")
	taxonomy, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "templates", "routing-taxonomy.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(taxonomy), "**Direct common capture.**") {
		t.Fatal("taxonomy template has no Direct common capture rule")
	}

	capture, err := os.ReadFile(filepath.Join(root, "skills", "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(capture))

	const reference = "taxonomy's \"Direct common capture\" rule"
	selfCheck := strings.Index(text, "state per entry how it passes this self-check:")
	if selfCheck < 0 {
		t.Fatal("capture has no proposal self-check")
	}
	route := strings.Index(text[selfCheck:], "- **Route**:")
	if route < 0 {
		t.Fatal("proposal self-check has no route line")
	}
	if !strings.Contains(text[selfCheck+route:], reference) {
		t.Errorf("route line does not evaluate the entry against the %s", reference)
	}
	if !strings.Contains(text, "Evaluate every entry against the "+reference) {
		t.Errorf("direct common capture is offered on the agent's initiative instead of evaluated for every entry")
	}
	// The criteria stay in the taxonomy.
	if strings.Contains(text, "team-ready, complete") {
		t.Errorf("capture restates the taxonomy's direct-common criteria; it should only reference the rule")
	}

	// The route is evaluated in the proposal, which comes after the bundle
	// preflight. The preflight still stops on a dirty checkout, and nothing in
	// the routing text may read as a way past that stop.
	preflight := strings.Index(text, "## Synchronize managed bundles")
	flow := strings.Index(text, "## Flow (encoded reading order)")
	if preflight < 0 || flow < 0 || preflight > flow || flow > selfCheck {
		t.Fatal("preflight, flow, and proposal self-check are missing or out of order")
	}
	if !strings.Contains(text[preflight:flow], "Any output is uncommitted work: stop") {
		t.Errorf("preflight no longer stops on a dirty checkout")
	}
	for _, bypass := range []string{
		"whatever the state of the personal checkout",
		"even if the personal checkout",
		"despite the preflight",
	} {
		if strings.Contains(text, bypass) {
			t.Errorf("capture contains %q, which reads as bypassing the preflight stop", bypass)
		}
	}
}

// TestPromoteVerifiesOnlySubstantiveRewrites pins the two-path rule in the
// promote skill: a mechanical promotion keeps the single evidence check, while a
// rewrite or a content-changing heal first runs capture's draft verification and
// lands verbatim. Dropping either path, or adding a second confirmation prompt,
// would change what the operator is vouching for, so the test fails on both.
func TestPromoteVerifiesOnlySubstantiveRewrites(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "daim-promote", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)

	begin := strings.Index(text, "**Verify rewritten prose before the review")
	if begin < 0 {
		t.Fatal("promote skill has no rewrite-verification rule in the batch review")
	}
	rule := text[begin:]
	if end := strings.Index(rule, "After any changes, ask the responsible operator"); end >= 0 {
		rule = rule[:end]
	} else {
		t.Fatal("rewrite-verification rule is not followed by the evidence question")
	}
	// The skill wraps prose at 120 columns, so a phrase may span a line break.
	rule = flattenSpace(rule)

	// The lightweight path: mechanical operations are named and left on the
	// existing evidence check.
	for _, want := range []string{
		"Most promotions are mechanical",
		"id changes",
		"`verified` is added",
		"substituted",
		"dropped",
		"evidence check below is the whole gate",
	} {
		if !strings.Contains(rule, want) {
			t.Errorf("rewrite-verification rule lost the mechanical path marker %q", want)
		}
	}
	// The substantive path: both triggers, and the delegation to capture.
	for _, want := range []string{
		"changes the entry's substantive knowledge",
		"heals a common entry",
		"changed content",
		"`/daim-capture`'s \"Verify the draft\"",
		"evidence-boundary line",
		"unresolved uncertainty",
	} {
		if !strings.Contains(rule, want) {
			t.Errorf("rewrite-verification rule lost the substantive path marker %q", want)
		}
	}
	// One confirmation only: the rule adds no prompt block of its own and hands
	// off to the existing evidence question.
	if strings.Contains(rule, "```") {
		t.Errorf("rewrite-verification rule introduces its own prompt block; the evidence question is the only confirmation:\n%s", rule)
	}
	if !strings.Contains(rule, "evidence question") {
		t.Errorf("rewrite-verification rule does not hand off to the existing evidence question")
	}

	// The landing step writes the confirmed version and keeps the later
	// PR-change rule.
	landing := flattenSpace(text[strings.Index(text, "## Land: move-and-heal, then PR"):])
	for _, want := range []string{
		"written as the version the operator confirmed in the batch review, verbatim",
		"returns to that review",
		"refreshes their verification event",
	} {
		if !strings.Contains(landing, want) {
			t.Errorf("landing step lost %q", want)
		}
	}
}

// TestProposalChecksDerivationSources pins that every proposal applies the
// format spec's sources rules to each entry, so a derived entry cannot reach the
// operator's evidence question with no derivation source or with only the code
// it describes. Capture names the rules in its self-check rather than adding
// criteria of its own, and promote applies that self-check before its evidence
// question, since a mechanical promotion never runs capture's proposal.
func TestProposalChecksDerivationSources(t *testing.T) {
	root := filepath.Join("..", "..")
	contract, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "templates", "index-contract.md"))
	if err != nil {
		t.Fatal(err)
	}
	rules := []string{"`sources` is derivation, not subject", "Provenance outlives the entry"}
	for _, rule := range rules {
		if !strings.Contains(string(contract), "**"+rule+".**") {
			t.Fatalf("format spec template has no %q rule", rule)
		}
	}

	capture, err := os.ReadFile(filepath.Join(root, "skills", "daim-capture", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := flattenSpace(string(capture))
	begin := strings.Index(text, "- **Sources**:")
	if begin < 0 || begin < strings.Index(text, "## Operating mode") {
		t.Fatal("capture's proposal self-check has no Sources line")
	}
	line := text[begin:]
	if end := strings.Index(line[1:], "- **"); end >= 0 {
		line = line[:end+1]
	}
	for _, rule := range rules {
		if !strings.Contains(line, "\""+rule+"\" rule") {
			t.Errorf("capture's Sources self-check does not name the format spec's %q rule", rule)
		}
	}

	promote, err := os.ReadFile(filepath.Join(root, "skills", "daim-promote", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	ptext := flattenSpace(string(promote))
	check := strings.Index(ptext, "`/daim-capture`'s Sources self-check")
	question := strings.Index(ptext, "After any changes, ask the responsible operator")
	if check < 0 || question < 0 || check > question {
		t.Error("promote does not apply capture's Sources self-check before its evidence question")
	}
}

// TestSkillsApplyCodeRestatementRule pins that the format spec owns the rule
// against repeating what the code already says, and that capture's draft
// passes and daim-audit's semantic checks name it rather than restating its
// criteria.
func TestSkillsApplyCodeRestatementRule(t *testing.T) {
	root := filepath.Join("..", "..")
	contract, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "templates", "index-contract.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contract), "**What the code already says.**") {
		t.Fatal("format spec template has no What the code already says rule")
	}
	// A fact a reader needs to find the code is not visible from the code
	// they have not found yet, so the rule keeps it explicitly.
	if !strings.Contains(flattenSpace(string(contract)), "or the name or place a reader needs to locate the code") {
		t.Error("format spec's code-restatement rule does not keep how to find the code")
	}
	const rule = "format spec's \"What the code already says\" rule to each statement"
	for _, skill := range []string{"daim-capture", "daim-audit"} {
		data, err := os.ReadFile(filepath.Join(root, "skills", skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		text := flattenSpace(string(data))
		if !strings.Contains(text, rule) {
			t.Errorf("%s does not apply the %s", skill, rule)
		}
		if strings.Contains(text, "a signature, a field list") {
			t.Errorf("%s restates the format spec's code-restatement criteria", skill)
		}
	}
}

// TestContractTemplatesStateEachRuleOnce pins where the seeded contract keeps
// each rule. The format spec owns entry quality, provenance, verification, and
// the common-bundle publishing invariant; the taxonomy owns routing,
// eligibility, and audience boundaries; other mentions refer to the owner. The
// order of audit, evidence check, and commits, and every confirmation step,
// belong to the skills, whose audit loop can end on a settled gap as well as a
// clean audit.
func TestContractTemplatesStateEachRuleOnce(t *testing.T) {
	templates := filepath.Join("..", "..", "internal", "scaffold", "templates")
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(templates, name))
		if err != nil {
			t.Fatal(err)
		}
		return flattenSpace(string(data))
	}
	taxonomy, contract := read("routing-taxonomy.md"), read("index-contract.md")

	begin := strings.Index(contract, "### Publishing to a common bundle")
	if begin < 0 {
		t.Fatal("format spec template has no common-bundle publishing rules")
	}
	publishing := contract[begin:]
	if end := strings.Index(publishing[1:], "### "); end >= 0 {
		publishing = publishing[:end+1]
	}
	for _, want := range []string{
		"**Through a pull request only.**",
		"**Independently audited.**",
		"reviewed the content of every entry being published",
		"resolved, or explicitly settled by the responsible operator",
		"Catalog rows, a new directory's description, `log.md` milestone lines, and `verified` metadata are bookkeeping and need no audit",
		"**Checked against its evidence.**",
		"for a self-sourced normative or process entry",
		"A human `verified` event",
		"covers the text being published",
		"**Checked again after substantive review changes.**",
		"**Events are retained.**",
		"**Verified heals.**",
		"**Approval is not verification.**",
	} {
		if !strings.Contains(publishing, want) {
			t.Errorf("format spec's publishing rules lack %q", want)
		}
	}

	// The format spec states once what generated catalogs own and list, and
	// how a person's actor id is chosen.
	for _, want := range []string{
		"`daim catalog` owns up to two sections of each: `## Subdirectories`, which lists the child directories that hold entries at any depth, each described by the first paragraph under its own `index.md`'s H1, and `## Entries`",
		"A person's `human:<id>` is their GitHub username",
		"`title` and `description` are plain text, not markdown",
		"As a structural file, the spec carries no `verified` event.",
	} {
		if !strings.Contains(contract, want) {
			t.Errorf("format spec template lacks %q", want)
		}
	}

	const link = "(index.md#publishing-to-a-common-bundle)"
	direct := strings.Index(taxonomy, "**Direct common capture.**")
	gates := strings.Index(taxonomy, "## Curation gates by layer")
	if direct < 0 || gates < 0 || !strings.Contains(taxonomy[direct:gates], link) || !strings.Contains(taxonomy[gates:], link) {
		t.Error("taxonomy's direct-capture rule and shared-bundle gate must refer to the format spec's publishing rules")
	}
	if strings.Contains(taxonomy, "## Operating mode") || strings.Contains(taxonomy, "`verified`") {
		t.Error("taxonomy template restates the publishing procedure")
	}
	for name, text := range map[string]string{"routing taxonomy": taxonomy, "format spec": contract} {
		for _, order := range []string{"audit is clean", "last commit before", "once the branch's audit", "first common-bundle commit"} {
			if strings.Contains(text, order) {
				t.Errorf("%s template states the skills' order of steps: %q", name, order)
			}
		}
	}

	// Each remaining rule has one place: the format spec owns pointer
	// provenance, the taxonomy owns the cross-audience supersede exception
	// that the correction rule refers to, and daim.yaml owns the vocabulary.
	if strings.Contains(taxonomy, "discovery provenance") || !strings.Contains(contract, "how the pointer was discovered goes in `sources` or the body") {
		t.Error("pointer discovery provenance must be stated only in the format spec")
	}
	if !strings.Contains(taxonomy, "Cross-layer supersede is recorded only as `superseded-by`") ||
		!strings.Contains(contract, "(routing-taxonomy.md#provenance-and-sharing-scope)") {
		t.Error("the format spec's correction rule does not refer to the taxonomy's cross-audience supersede rule")
	}
	if !strings.Contains(contract, "Each bundle's own root `daim.yaml` is authoritative") ||
		!strings.Contains(contract, "| `type` | always | One of the `entry_types` in the destination bundle's own `daim.yaml`") ||
		strings.Contains(contract, "One of the entry types below") {
		t.Error("format spec template does not take entry types from the destination bundle's daim.yaml")
	}
	for _, rule := range []string{"**One copy.**", "**Candidates.**", "**Common readership.**", "**Narrower copies retire.**"} {
		if !strings.Contains(taxonomy, rule) {
			t.Errorf("taxonomy's contract location rules lack %s", rule)
		}
	}
	if !strings.Contains(contract, "(routing-taxonomy.md#where-the-contract-lives)") || strings.Contains(contract, "retires") {
		t.Error("format spec restates where the contract lives instead of referring to the taxonomy")
	}

	// Rules the taxonomy owns are stated there and only referred to in the
	// format spec, and the other way round.
	if !strings.Contains(taxonomy, "**Aboutness is metadata, not location.**") || strings.Contains(contract, "Aboutness is metadata") {
		t.Error("the aboutness rule must be stated only in the taxonomy")
	}
	if !strings.Contains(contract, "may be self-sourced and carry none") || strings.Contains(taxonomy, "carries no `sources`") {
		t.Error("self-sourced entries must be defined only in the format spec")
	}
	if strings.Count(strings.ToLower(contract), "approval or merge alone") != 1 {
		t.Error("the format spec must say once that approval or merge does not verify")
	}
	if strings.Count(taxonomy, "no promotion review") != 1 {
		t.Error("the taxonomy must state the single-layer gate once")
	}
	// The templates state what must hold, not how the skills get there.
	for name, text := range map[string]string{"routing taxonomy": taxonomy, "format spec": contract} {
		for _, step := range []string{"checkpoint", "Reconciliation checks", "reconciliation sweep", "write that question", "before the change is committed", "Reporting that no new entry"} {
			if strings.Contains(text, step) {
				t.Errorf("%s template describes skill procedure: %q", name, step)
			}
		}
	}
}

// TestAuditComesBeforePush pins where an independent audit sits in the writing
// skills. Capture commits a personal entry locally and runs the audit before
// pushing unless the operator declines it. Direct common capture and promote stop
// between the common commit and the push, so a reviewer never sees unaudited
// content. Direct capture is new prose and never skips the stop; promote skips
// it only when an earlier audit already saw the prose, sources, and links that
// will be published.
func TestAuditComesBeforePush(t *testing.T) {
	read := func(skill string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "skills", skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		return flattenSpace(string(data))
	}

	// The skills require /daim-audit, so it has to ship beside them under the
	// name they invoke.
	if !strings.HasPrefix(read("daim-audit"), "--- name: daim-audit ") {
		t.Fatal("skills/daim-audit/SKILL.md does not declare the daim-audit skill that capture and promote require")
	}

	capture := read("daim-capture")
	begin := strings.Index(capture, "### 7. Write")
	end := strings.Index(capture, "## Provenance")
	if begin < 0 || end < begin {
		t.Fatal("capture has no write step before its provenance section")
	}
	write := capture[begin:end]
	for _, want := range []string{
		"Before pushing, run the audit loop in `references/audit-loop.md` in this skill's directory on the commit.",
		"recommended, not required, for a personal capture",
		"Otherwise the end of the loop is not consent to publish, so ask once, saying how the loop ended",
		"Committed <short sha> to the personal bundle (<audit clean, or what was cut or not re-audited>). Push it?",
	} {
		if !strings.Contains(write, want) {
			t.Errorf("capture's write step lacks %q", want)
		}
	}

	// The audit runs in one read-only subagent with fresh context, so the
	// operator stays in the writing session. Fixes narrow or remove claims
	// rather than adding new ones, re-audits are sized to the change, a clean
	// audit ends the loop unless an item waits for the operator, polish never
	// reopens it, and after two rounds the default is to cut what remains. The
	// manual prompt stays as a fallback. The loop lives in its own reference
	// file, so promote and direct common capture read it without the rest of
	// capture.
	loopData, err := os.ReadFile(filepath.Join("..", "..", "skills", "daim-capture", "references", "audit-loop.md"))
	if err != nil {
		t.Fatal(err)
	}
	loop := flattenSpace(string(loopData))
	if !strings.HasPrefix(loop, "# Audit loop ") || strings.Contains(capture, "## Audit loop") {
		t.Fatal("the audit loop is not in its own reference file")
	}
	for _, want := range []string{
		"Start one read-only audit subagent with fresh context",
		"no custom agent configuration is needed",
		"not this session's reasoning or conclusions",
		"do not edit, commit, or push",
		"check each one against its evidence before acting on it",
		"Where such a fix exists, apply it without asking, even if other fixes could also work, and say in one line what was resolved this way, so the operator can overrule it.",
		"Bring to the operator only what needs their knowledge or authority: a fact only they can confirm, a choice of evidence or audience, a route or publication choice, a plan or record edit, or a finding that does not hold up against its evidence, with the reason.",
		"Wait for their answer before going on",
		"by narrowing or removing the claim, not by adding supporting claims of your own",
		"including one that adds a version boundary checked against its evidence, since the audit has already checked that edit.",
		"Where the host can continue the earlier audit subagent, give it the new commit and ask it to re-audit under the same instructions",
		"otherwise start a new subagent with the task above.",
		"**Removals and link repairs.** The change only removes whole claims or repairs links, and everything that remains keeps its claims, their scope, and their evidence: skip the re-audit, or scope it to the diff since the last audit.",
		"Removing a qualifier or condition, or changing a source or `resource` yourself, changes what remains, so it gets the full audit.",
		"scoped to <every entry the change adds or changes>",
		"Provided no item is still waiting for the operator, the loop ends when: - an audit is clean; - a change that step 3 lets skip the re-audit resolves every remaining finding; - the operator has settled every open item without a further change; or - the cuts in step 5 are made.",
		"3. If anything changed, update catalogs, lint, and commit it. Then audit again, covering every entry the change touches, unless one of these exceptions applies:",
		"**The audit's exact edits.** The round's changes are only exact edits the audit supplied, applied word for word, polish and evidence fixes alike, such as a corrected source link: skip the re-audit, since the audit already checked them. Rewrapping prose lines does not count as a change when only soft line breaks move and the rendered text stays the same; rewrapping inside a code block or example does. Anything the writer words itself is new prose.",
		"Apply the handoff's polish with the round's fixes; step 3 decides whether the round needs a re-audit.",
		"The loop has at most two audit rounds. If the second still has findings, cut the whole claims they concern by default instead of fixing forward",
		"What remains was audited, so the loop ends without a third round.",
		"If the entry already carries a human `verified` event, ask the responsible operator to check the revised entry again before committing the cut. Only on an explicit yes, append their fresh human event beside the existing events in the same commit as the cut.",
		"On a no, do not commit the cut; bring the entry back to the operator as an open item",
		"When the host cannot start a subagent, or the operator prefers to audit in a separate session",
		"Invoke /daim-audit on commit <short sha> in <bundle checkout path>, scoped to <every entry the change adds or changes>.",
	} {
		if !strings.Contains(loop, want) {
			t.Errorf("capture's audit loop lacks %q", want)
		}
	}
	if strings.Contains(write, "Commit and push") {
		t.Error("capture's write step still pushes as part of the write")
	}
	if !strings.Contains(capture, "write and commit them to the personal bundle?") ||
		strings.Contains(capture, "write, commit, and push them") {
		t.Error("capture's personal confirmation still authorizes the push")
	}

	promote := read("daim-promote")
	commit := strings.Index(promote, "Commit the common additions on a branch")
	audit := strings.Index(promote, "run the audit loop in `../daim-capture/references/audit-loop.md` on the branch commit")
	push := strings.Index(promote, "Then push the branch.")
	if commit < 0 || audit < 0 || push < 0 || !(commit < audit && audit < push) {
		t.Fatal("promote does not stop for an audit between the common commit and the push")
	}
	// The skip covers only changes the earlier audit already saw the result of:
	// a changed link, source, or prose means the published content was never
	// audited.
	for _, want := range []string{
		"an id move, catalog updates with a new directory's description, the `log.md` milestone line, and the `verified` event are bookkeeping and keep the skip",
		"A substituted link, a dropped or replaced source or `resource`, a substantive rewrite, or a content-changing heal removes it",
	} {
		if !strings.Contains(promote[commit:push], want) {
			t.Errorf("promote's audit stop lost its skip condition %q", want)
		}
	}
	// A clean audit from a subagent is not human consent: the evidence question
	// still follows it.
	const notConsent = "When the loop ends, continue with the evidence question; the audit result is not that consent."
	if !strings.Contains(promote[commit:push], notConsent) {
		t.Error("promote treats a clean audit as the operator's consent")
	}

	// Capture keeps the route and routing question and hands the rest of the
	// direct-common procedure to a reference file read only for that route.
	if !strings.Contains(capture, "**Direct common capture.**") ||
		!strings.Contains(capture, "After an explicit yes, follow `references/direct-common.md` in this skill's directory.") {
		t.Fatal("capture does not hand the direct-common procedure to its reference file")
	}
	directData, err := os.ReadFile(filepath.Join("..", "..", "skills", "daim-capture", "references", "direct-common.md"))
	if err != nil {
		t.Fatal(err)
	}
	direct := flattenSpace(string(directData))
	commit = strings.Index(direct, "Commit on the capture branch")
	audit = strings.Index(direct, "run the audit loop in `references/audit-loop.md` in this skill's directory on that commit")
	push = strings.Index(direct, "Before any push")
	if commit < 0 || audit < 0 || push < 0 || !(commit < audit && audit < push) {
		t.Fatal("direct common capture does not stop for an audit between its commit and the push")
	}
	if !strings.Contains(direct[commit:push], "this audit has no skip") {
		t.Error("direct common capture's audit stop must not be skippable")
	}
	if !strings.Contains(direct[commit:push], notConsent) {
		t.Error("direct common capture treats a clean audit as the operator's consent")
	}

	// Fix rounds need no confirmation, and the operator's evidence check comes
	// once, after the audit loop ends, so it covers the text that is published.
	// The loop can also end on the operator's settlement of an open item, such
	// as an accepted audit gap, so the skills wait for the loop's end rather
	// than for a clean audit, which would stall them there.
	for name, skill := range map[string]string{"capture": capture, "direct common capture": direct, "promote": promote} {
		if strings.Contains(skill, "the audit is clean") || strings.Contains(skill, "commit's audit is clean") {
			t.Errorf("%s waits for a clean audit instead of the end of the audit loop", name)
		}
	}
	// The verified event is written in a last commit, which also keeps fix
	// commits clear of the verified-stale lint rule.
	if !strings.Contains(direct[commit:push], "`references/audit-loop.md`") {
		t.Error("direct common capture does not use capture's audit loop")
	}
	if strings.Contains(capture, "returns to step 6, and lint runs again before the fix is committed") ||
		strings.Contains(capture, "needs the operator's evidence check again") {
		t.Error("capture still asks the operator again on each audit fix")
	}
	evidence := strings.Index(direct, "5. Ask the evidence question above for every entry.")
	if evidence < commit || evidence > push || !strings.Contains(direct[evidence:push], "in one last commit after lint") {
		t.Error("direct common capture does not ask the evidence question after the audit and record it last")
	}
	pevidence := strings.Index(promote, "Then ask the responsible operator: \"Have you checked every proposed entry")
	pcommit := strings.Index(promote, "Commit the common additions on a branch")
	ppush := strings.Index(promote, "Then push the branch.")
	if pevidence < pcommit || pevidence > ppush || !strings.Contains(promote[pevidence:ppush], "in one last commit after lint") {
		t.Error("promote does not ask the evidence question after the audit and record it last")
	}
	// A content-changing heal of an already verified entry needs its fresh
	// event in the same commit, or verified-stale rejects it before the audit,
	// so that one case keeps the evidence question before the commit. Capture
	// states the exception once; promote and the direct-common steps refer to it.
	if !strings.Contains(capture, "One exception: a content-changing heal of an entry that already carries a human `verified` event needs a fresh event in the same commit") {
		t.Error("capture lacks the exception for heals of already verified entries")
	}
	if !strings.Contains(direct, "a content-changing heal of an already verified entry follows the exception under `SKILL.md`'s \"Provenance (every entry)\"") {
		t.Error("direct common capture does not apply the verified-heal exception")
	}
	if !strings.Contains(promote, "follows `/daim-capture`'s \"Provenance (every entry)\" exception and gets its evidence question here, before the commit") {
		t.Error("promote does not apply capture's verified-heal exception")
	}
	for name, text := range map[string]string{"capture": capture, "promote": promote} {
		if strings.Contains(text, "first common-bundle commit") || strings.Contains(text, "first common commit") {
			t.Errorf("%s still records verification in the first common-bundle commit", name)
		}
	}

	// The handoff carries only what the receiving session acts on, so a clean
	// result is one bare line tied to the audited commit. A default check that
	// could not run is a decision for the operator, not a footnote under a clean
	// result. Someone else's change has no waiting session, so it gets a draft
	// review comment instead of a prompt.
	auditSkill := read("daim-audit")
	for _, want := range []string{
		"Passed checks, scope, exclusions, and the reasoning behind each finding stay in the report.",
		"Each finding and decision carries the evidence links it rests on",
		"and each fix is given as the report states it.",
		"State the exact edit for a mechanical correction",
		"including a version boundary checked against its evidence)",
		"or for a plain-language rewrite of a specific sentence.",
		"state what the fix must achieve, such as a narrower claim, a split, or a different route, and leave the wording to the session that writes the entry",
		"A default check of this skill that could not run makes the audit not clean. Put it in the decision list",
		"A clean audit needs no prompt envelope.",
		"daim-audit clean: <store or PR> at <short commit> (<scope, when narrower than the commit>).",
		"When this skill runs as a subagent for the session that made the change, that session receives its result directly",
		"The writing session applies any exact edit this audit supplies, polish or a finding's fix such as a corrected source link, without a re-audit",
		"A rewrite that would change one is a finding, not polish.",
		"Polish to apply without a re-audit:",
		"in the decision list only questions the operator alone can answer",
		"Where the live contract or a fix that narrows or removes the claim settles a question, give that fix instead.",
		"Give polish its own section of exact rewrites.",
		"Suggest polish only when the audit also has findings or decisions; a clean audit stays clean without it.",
		"without the paste instruction or the prompt markers.",
		"When someone else made the change, such as a colleague's pull request, no session of the operator's is waiting for it, so end without a prompt.",
		"end with a draft pull-request review comment that holds the fixes and decisions under the same evidence and wording rules, and post it only with the operator's approval.",
	} {
		if !strings.Contains(auditSkill, want) {
			t.Errorf("daim-audit's handoff prompt lacks %q", want)
		}
	}
	// The exact-edit versus fix-goal rule is stated once, in the report, so no
	// part of the skill can demand an exact edit for every finding.
	if strings.Contains(auditSkill, "the exact proposed edit, rename, split, route, or command") {
		t.Error("daim-audit still requires an exact edit for every finding")
	}
	if strings.Contains(auditSkill, "Not checked:") {
		t.Error("daim-audit's handoff prompt still carries a Not checked line")
	}
}

// TestProposalSummarizesChangedEntries pins how a proposal shows each entry. A
// new entry is shown in full, since the operator has not seen it. An entry that
// already exists in a bundle is shown as a summary of its changes plus the
// scratch file that holds its final version, so the change is not buried in
// text the operator already knows while the confirmation still covers written
// prose. Capture owns the rule; promote and triage name its step instead of
// carrying their own instruction.
func TestProposalSummarizesChangedEntries(t *testing.T) {
	skillsDir := filepath.Join("..", "..", "skills")
	read := func(skill string) string {
		data, err := os.ReadFile(filepath.Join(skillsDir, skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		return flattenSpace(string(data))
	}

	capture := read("daim-capture")
	begin := strings.Index(capture, "### 6. Propose and confirm")
	end := strings.Index(capture, "### 7. Write")
	if begin < 0 || end < begin {
		t.Fatal("capture has no propose step before its write step")
	}
	step := capture[begin:end]
	for _, want := range []string{
		"Show a new entry's complete text.",
		"For an entry that already exists in a bundle, show a summary of the changes instead",
		"the path of the scratch file that holds its complete final version",
		"the confirmation covers exactly what it holds",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("capture's propose step lacks %q", want)
		}
	}

	const reference = "`/daim-capture`'s \"Propose and confirm\""
	for _, caller := range []string{"daim-promote", "daim-triage"} {
		text := read(caller)
		if !strings.Contains(text, reference) {
			t.Errorf("%s does not defer to %s for how an existing entry is shown", caller, reference)
		}
		for _, stale := range []string{"the complete drafted entry", "put that final prose"} {
			if strings.Contains(text, stale) {
				t.Errorf("%s still shows every revised entry in full: %q", caller, stale)
			}
		}
	}
}

// TestTriageStagingCommitIsScoped guards the safety boundary of the one commit
// triage makes in the runtime's own staging repository. That repository is
// written continuously and carries unrelated changes as a matter of course, so
// the commit has to be exactly the sweep's paths: an explicit path-scoped add,
// a staged-set check, a fetch before the push, and no command that rewrites or
// broadens what the sweep did not touch.
func TestTriageStagingCommitIsScoped(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "daim-triage", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	begin := strings.Index(text, "**Commit and push the staging store")
	if begin < 0 {
		t.Fatal("staging-commit step is missing")
	}
	section := text[begin:]
	if end := strings.Index(section, "**Handoff integrity.**"); end >= 0 {
		section = section[:end]
	}
	section = flattenSpace(section)

	for _, want := range []string{
		"rev-parse --show-toplevel",
		"deletions included",
		"git -C <top> diff --cached --name-only",
		"stop and report it",
		"git -C <top> add -- <paths>",
		"git -C <top> fetch origin",
		"git -C <top> push",
		"leave the commit in place",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("staging-commit step lacks %q", want)
		}
	}
	// The sequence is the safety: an index precheck before the add, the add,
	// a second index check that the staged set is exactly the allowlist, the
	// commit, the fetch, and only then the push. Each step is searched after the
	// previous one, so the two index checks must be distinct occurrences and a
	// missing or misplaced step fails rather than being skipped.
	order := []string{
		"git -C <top> diff --cached --name-only",
		"git -C <top> add -- <paths>",
		"git -C <top> diff --cached --name-only",
		"exactly the allowlist",
		"Then commit",
		"git -C <top> fetch origin",
		"git -C <top> push",
	}
	cursor := 0
	for i, step := range order {
		at := strings.Index(section[cursor:], step)
		if at < 0 {
			t.Errorf("staging-commit step lacks %q at position %d of the required sequence %q", step, i+1, order)
			break
		}
		cursor += at + len(step)
	}
	for _, forbidden := range []string{
		"git add -A", "git add --all", "git add .", "add -u",
		"--force", "push -f", "git stash", "git rebase", "git merge", "git reset", "git clean", "git checkout --",
	} {
		if strings.Contains(section, forbidden) {
			t.Errorf("staging-commit step contains %q, which can rewrite or broaden the sweep's changes", forbidden)
		}
	}
}

// TestCaptureWordingTripwireIsRunnable pins the advisory grep the capture skill
// runs over each draft. The patterns are ERE in the skill and RE2 here; the
// constructs used (\b, alternation, ?, character classes) mean the same in
// both, so compiling and probing them here catches a broken edit before a
// session runs it against a real draft.
func TestCaptureWordingTripwireIsRunnable(t *testing.T) {
	path := filepath.Join("..", "..", "skills", "daim-capture", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	var command string
	for _, line := range lines {
		if strings.HasPrefix(line, "grep -n -i -E ") && strings.HasSuffix(line, " <draft-file>") {
			command = line
			break
		}
	}
	if command == "" {
		t.Fatal("advisory wording tripwire command is missing from the capture skill")
	}

	var patterns []*regexp.Regexp
	for _, part := range strings.Split(command, " -e ")[1:] {
		quoted := strings.TrimSuffix(part, " <draft-file>")
		if !strings.HasPrefix(quoted, "'") || !strings.HasSuffix(quoted, "'") {
			t.Fatalf("tripwire pattern is not single-quoted: %s", quoted)
		}
		re, err := regexp.Compile("(?i)" + strings.Trim(quoted, "'"))
		if err != nil {
			t.Fatalf("tripwire pattern does not compile: %v", err)
		}
		patterns = append(patterns, re)
	}
	if len(patterns) < 2 {
		t.Fatalf("expected a wording pattern and a quantity pattern, got %d", len(patterns))
	}

	matches := func(s string) bool {
		for _, re := range patterns {
			if re.MatchString(s) {
				return true
			}
		}
		return false
	}
	for _, s := range []string{
		"The parser always rejects a blank value.",     // absolute
		"Only the default branch is refreshed.",        // exclusivity
		"The retry stops because the budget is spent.", // causal
		"Retries stop after 3 attempts.",               // quantity
		"The check guarantees a clean tree.",           // future guarantee
	} {
		if !matches(s) {
			t.Errorf("tripwire misses high-risk wording: %q", s)
		}
	}
	for _, s := range []string{
		"Allow the operator to decide.", // "all" inside a word
		"Nevertheless the sweep ran.",   // "never" inside a word
		"Read the routing taxonomy first.",
	} {
		if matches(s) {
			t.Errorf("tripwire fires on benign wording: %q", s)
		}
	}
}

// TestWritingSkillsRequireEditableSources keeps cached sources out of every
// workflow that writes or runs Git. A cached source reports editable: false,
// but nothing enforces that unless each writing skill checks it before writing.
func TestWritingSkillsRequireEditableSources(t *testing.T) {
	skillsDir := filepath.Join("..", "..", "skills")
	for skill, phrases := range map[string][]string{
		"daim-capture": {
			"must have `status: ready` and `editable: true`",
			"Write only to sources with `editable: true`",
			"For each `role: bundle` source with `editable: true`",
			"never run Git commands against its `read_path`",
			"root `index.md` (its `read_path`",
		},
		"daim-promote": {"Both must have `editable: true`"},
		"daim-triage":  {"the staging source must have `editable: true`"},
	} {
		data, err := os.ReadFile(filepath.Join(skillsDir, skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		text := flattenSpace(string(data))
		for _, phrase := range phrases {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s no longer says %q", skill, phrase)
			}
		}
	}
}

// The acceptance run of capture and promote found the skills maintaining a root
// table the catalogs now generate, reading a stale remote default branch,
// pushing bundles that have no remote, and deriving the operator's actor id
// from the Git identity. These pin the rules that replaced each.
func TestSkillsFollowGeneratedListingsAndOperatorID(t *testing.T) {
	read := func(path string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", "skills", path))
		if err != nil {
			t.Fatal(err)
		}
		return flattenSpace(string(data))
	}
	capture, promote := read("daim-capture/SKILL.md"), read("daim-promote/SKILL.md")
	direct := read("daim-capture/references/direct-common.md")
	loop := read("daim-capture/references/audit-loop.md")

	for name, text := range map[string]string{"capture": capture, "promote": promote, "direct-common": direct} {
		if strings.Contains(text, "## Contents") {
			t.Errorf("%s still maintains a hand-written Contents table", name)
		}
		if strings.Contains(text, "git identity") && !strings.Contains(text, "never the Git identity") {
			t.Errorf("%s derives the operator id from the Git identity", name)
		}
	}
	for _, want := range []string{
		"`git -C <path> remote set-head origin --auto`",
		"`git -C <path> merge --ff-only origin/<branch>`",
		"**Place it by the taxonomy's directory rule.**",
		"so it covers the audited text, as a list a reviewer can append to",
		"A new directory gets a one-line description under the H1 of its `index.md`",
		"A bundle without an `origin` remote has nothing to push",
		"`<operator-id>` is the operator's GitHub username (`gh api user --jq .login`; ask only if that fails)",
	} {
		if !strings.Contains(capture, want) {
			t.Errorf("capture lacks %q", want)
		}
	}
	if !strings.Contains(loop, "When a round has both, ask first, then apply both in one commit") {
		t.Error("the audit loop lacks the rule for a round with both fixes and decisions")
	}
	for _, want := range []string{
		"the taxonomy's \"Provenance and sharing scope\"",
		"*Common branch*: first start a descriptive branch",
		"The common checkout also needs an `origin` remote",
		"restore every tracked personal path this run changed, catalogs included",
		"Delete no untracked file: report the ones `git -C <personal-path> status --porcelain --untracked-files=all` lists",
		"in the list form and with the `<operator-id>` that `/daim-capture`'s \"Provenance (every entry)\" defines",
	} {
		if !strings.Contains(promote, want) {
			t.Errorf("promote lacks %q", want)
		}
	}
}

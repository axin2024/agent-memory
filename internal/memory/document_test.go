package memory

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func documentTestGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	output, err := exec.Command("git", append([]string{"-C", directory, "-c", "user.name=Document Fixture",
		"-c", "user.email=fixture@invalid.local", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", args[0], err, output)
	}
	return strings.TrimSpace(string(output))
}

func documentTestFile(t *testing.T, repo, name, text string) {
	t.Helper()
	target := filepath.Join(repo, name)
	noError(t, os.MkdirAll(filepath.Dir(target), 0700))
	noError(t, os.WriteFile(target, []byte(text), 0600))
}

func documentTestCommit(t *testing.T, directory, title string) string {
	t.Helper()
	documentTestGit(t, directory, "add", "-A")
	documentTestGit(t, directory, "commit", "-m", title)
	return documentTestGit(t, directory, "rev-parse", "HEAD")
}

func TestDocumentsLifecycle(t *testing.T) {
	ctx, s, db, _, _ := openTest(t, "MEMORY_TEST_DOCUMENT_DSN")
	f := setupTeam(t, ctx, s, "source-sync")
	const space = "handbook"
	f.space(space, "author")
	dir := t.TempDir()
	documentTestGit(t, dir, "init", "--initial-branch=main")
	const v1 = "# Reimbursements\n\nThe reimbursement limit is 100 dollars.\n"
	const v2 = "# Reimbursements\n\nThe reimbursement limit is 80 dollars.\n"
	documentTestFile(t, dir, "docs/policy.md", v1)
	documentTestFile(t, dir, "reference/old-limit.md", v1)
	documentTestFile(t, dir, "private/other.md", "# Unrelated\n\nThis folder is outside both bindings.\n")
	first := documentTestCommit(t, dir, "Initial authorized evidence")
	repo := DocumentRepository{Directory: dir, Tenant: f.admin.Tenant, Space: space}
	noError(t, s.InstallDocumentRepositories(ctx, DocumentRepositories{"rehearsal": repo}))
	cfg := DocumentSourceInput{Repository: "rehearsal", Branch: "main", Prefixes: []string{"docs"}, Minutes: 30, Audience: "members", Enabled: true}
	_, err := s.SetDocumentSource(ctx, f.reader, space, f.purpose, "policy", cfg)
	verify(t, errors.Is(err, ErrDenied), "reader configured a source: %v", err)
	_, err = s.SetDocumentSource(ctx, f.admin, space, f.purpose, "policy", cfg)
	noError(t, err)
	cfg.Prefixes = []string{"reference"}
	_, err = s.SetDocumentSource(ctx, f.admin, space, f.purpose, "archive", cfg)
	noError(t, err)
	noError(t, s.SyncDueDocuments(ctx))
	primary, err := s.DocumentSourceDetails(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, primary, err).Cursor == first && len(primary.Documents) == 1 && primary.Documents[0].Path == "docs/policy.md", "incorrect first cursor or scope: %+v", primary)
	doc := primary.Documents[0].ID
	version, err := s.DocumentVersion(ctx, f.author, space, f.purpose, doc, first, "")
	anchor := must(t, version, err).Paragraphs[0].Anchor
	nominate := func(doc, version, anchor string) TeamNomination {
		t.Helper()
		item, err := s.NominateDocument(ctx, f.author, space, doc, DocumentNominationInput{Purpose: f.purpose,
			Revision: version, Anchor: anchor, Expires: f.now.Add(time.Hour)})
		return must(t, item, err)
	}
	initialEvidence := nominate(doc, first, anchor)
	old := f.publish(f.create(space, "initial", f.author, f.draft("reimbursement", "all staff", "", initialEvidence)))
	found := f.search(space, "reimbursement")
	verify(t, len(found.Hits) == 1 && found.Hits[0].ID == old.ID && found.Hits[0].Citations[0].Document.Revision == first &&
		found.Hits[0].Citations[0].Document.Start == 3, "MEM-01 wrong citation: %+v", found)
	current, err := s.DocumentVersion(ctx, f.reader, space, f.purpose, doc, first, anchor)
	verify(t, strings.Contains(must(t, current, err).Paragraphs[0].Text, "100 dollars"), "MEM-01 wrong original paragraph")
	_, err = s.DocumentVersion(ctx, f.outsider, space, f.purpose, doc, first, anchor)
	verify(t, errors.Is(err, ErrMissing), "MEM-01 foreign principal opened citation: %v", err)
	t.Log("MEM-01 published policy with source commit and exact line, denied foreign principal")

	documentTestFile(t, dir, "docs/policy.md", v2)
	documentTestFile(t, dir, "docs/too-large.txt", strings.Repeat("x", 32769))
	documentTestCommit(t, dir, "Fixture invalidates one file in the batch")
	failed, err := s.SyncDocumentSource(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, failed, err).Status == "invalid-batch", "MEM-04 oversized file should block the batch: %+v", failed)
	primary, err = s.DocumentSourceDetails(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, primary, err).Cursor == first && primary.Documents[0].Revision == first, "MEM-04 failed run moved successful cursor or visible doc")
	queue, err := s.DocumentImpacts(ctx, f.reviewer, space, f.purpose)
	verify(t, len(must(t, queue, err)) == 0 && f.search(space, "reimbursement").Hits[0].EvidenceStatus == "source-stale", "MEM-04 failed run exposed changes or omitted warning")
	noError(t, os.Remove(filepath.Join(dir, "docs/too-large.txt")))
	documentTestFile(t, dir, "docs/renewal.md", "# Renewal\n\nRenew the program each year.\n")
	second := documentTestCommit(t, dir, "Reimbursement policy changes to 80")
	synced, err := s.SyncDocumentSource(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, synced, err).Counts["modified"] == 1 && synced.Counts["added"] == 1 && synced.Previous == first, "MEM-04 continuation missed data: %+v", synced)
	replayed, err := s.SyncDocumentSource(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, replayed, err).Status == "unchanged" && len(replayed.Changes) == 0, "MEM-02 repeated commit gave changes")
	queue, err = s.DocumentImpacts(ctx, f.reviewer, space, f.purpose)
	verify(t, len(must(t, queue, err)) == 1, "MEM-02 expected one review per changed citation")
	impact, err := s.DocumentImpact(ctx, f.reviewer, space, f.purpose, queue[0].ID)
	verify(t, must(t, impact, err).Previous == first && impact.Next == second && strings.Contains(impact.Old.Paragraphs[0].Text, "100 dollars") &&
		strings.Contains(impact.New.Paragraphs[0].Text, "80 dollars") && len(impact.Contrasts) == 1 &&
		strings.Contains(impact.Contrasts[0].Paragraphs[0].Text, "100 dollars"), "MEM-02 missing side by side or conflicting alternate evidence: %+v", impact)
	verify(t, f.search(space, "reimbursement").Hits[0].EvidenceStatus == "review-required", "MEM-02 old claim missing risk marker")
	_, err = s.CreateTeamClaim(ctx, f.author, space, "reuse-stale-evidence",
		f.draft("reimbursement", "all staff", old.ID, initialEvidence), nil)
	verify(t, errors.Is(err, ErrInput), "MEM-02 new claim accepted a stale nomination: %v", err)
	t.Log("MEM-02 second commit queued once with 100, 80 and another authorized 100 paragraph")
	t.Log("MEM-04 rejected the whole invalid batch before advancing, then recovered all changes")

	next := f.publish(f.create(space, "replacement", f.author, f.draft("reimbursement", "all staff", old.ID, nominate(doc, second, anchor))))
	fixed, err := s.ResolveDocumentImpact(ctx, f.reviewer, space, f.purpose, impact.ID,
		DocumentImpactDecision{Action: "replace", Successor: next.ID, Reason: "Issuer confirmed the new allowance"})
	verify(t, must(t, fixed, err).Decision.Actor == f.reviewer.Actor && len(fixed.Votes) == 2 &&
		strings.Contains(fixed.Sentences[0], "100 dollars"), "MEM-03 lost historical decision evidence")
	found = f.search(space, "reimbursement")
	verify(t, len(found.Hits) == 1 && found.Hits[0].ID == next.ID && found.Hits[0].Citations[0].Document.Revision == second &&
		strings.Contains(found.Hits[0].Sentences[0], "80 dollars"), "MEM-03 did not return only the current approved revision")
	t.Log("MEM-03 approved 80 in a successor with prior votes retained")

	documentTestGit(t, dir, "mv", "docs/policy.md", "docs/release-policy.md")
	documentTestCommit(t, dir, "Move policy without changing its bytes")
	renamed, err := s.SyncDocumentSource(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, renamed, err).Counts["renamed"] == 1 && renamed.Changes[0].ID == doc, "MEM-04 rename lost identity")
	_, err = s.DocumentVersion(ctx, f.reader, space, f.purpose, doc, second, anchor)
	noError(t, err)
	documentTestGit(t, dir, "rm", "docs/release-policy.md")
	documentTestCommit(t, dir, "Delete policy")
	deleted, err := s.SyncDocumentSource(ctx, f.admin, space, f.purpose, "policy")
	verify(t, must(t, deleted, err).Counts["deleted"] == 1, "MEM-05 deletion not recorded")
	_, err = s.DocumentVersion(ctx, f.reader, space, f.purpose, doc, second, anchor)
	verify(t, errors.Is(err, ErrMissing) && len(f.search(space, "reimbursement").Hits) == 0, "MEM-05 deleted content stayed visible")
	_, err = s.ReindexTeam(ctx, f.admin, space, f.purpose, nil)
	noError(t, err)
	verify(t, len(f.search(space, "reimbursement").Hits) == 0, "MEM-05 reindex restored deleted statements")
	queue, err = s.DocumentImpacts(ctx, f.reviewer, space, f.purpose)
	verify(t, len(must(t, queue, err)) == 2 && queue[0].Kind == "deleted", "MEM-05 audit lost deletion impact")
	_, err = s.DocumentImpact(ctx, f.reader, space, f.purpose, queue[0].ID)
	verify(t, errors.Is(err, ErrDenied), "MEM-05 reader opened historical review: %v", err)
	withdrawn, err := s.ResolveDocumentImpact(ctx, f.reviewer, space, f.purpose, queue[0].ID,
		DocumentImpactDecision{Action: "withdraw", Reason: "Publisher deleted the rule"})
	verify(t, must(t, withdrawn, err).Decision.Action == "withdraw", "MEM-05 reviewer could not record withdrawal")
	_, err = s.SetDocumentSource(ctx, f.admin, space, f.purpose, "archive", DocumentSourceInput{})
	noError(t, err)
	var staleTerms int
	noError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM team_search_terms WHERE tenant=? AND space_id=? AND claim_id=?",
		f.admin.Tenant, space, next.ID).Scan(&staleTerms))
	verify(t, staleTerms == 0, "MEM-05 restricted search terms remain indexed")
	t.Log("MEM-05 deletion and source revocation were enforced, review evidence remains scoped")
}

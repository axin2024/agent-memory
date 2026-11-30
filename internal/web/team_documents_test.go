package web

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axin2024/agent-memory/internal/memory"
)

func TestDocumentsHTTPAndBrowser(t *testing.T) {
	dsn := os.Getenv("MEMORY_TEST_DOCUMENT_WEB_DSN")
	if dsn == "" {
		t.Skip("set MEMORY_TEST_DOCUMENT_WEB_DSN to a disposable schema")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := memory.Connect(dsn)
	check(err)
	defer db.Close()
	check(memory.Migrate(ctx, db))
	journal := filepath.Join(t.TempDir(), "journal")
	key := make([]byte, 32)
	check(memory.InitJournal(journal, key))
	service, err := memory.Open(ctx, db, journal, key)
	check(err)
	defer service.Close()
	const tenant, space, purpose = "document-browser", "manual", "operations"
	tokens := map[string]string{}
	for _, actor := range []string{"maintainer", "author", "reviewer", "reader", "outsider"} {
		token, err := service.Provision(ctx, tenant, actor, "owner", time.Hour)
		check(err)
		tokens[actor] = token
	}
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		output, err := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "user.name=Document Fixture",
			"-c", "user.email=fixture@invalid.local", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git fixture %s: %v %s", args[0], err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "--initial-branch=main")
	check(os.Mkdir(filepath.Join(repo, "docs"), 0700))
	const oldText = "The reimbursement limit is 100 dollars."
	const newText = "The reimbursement limit is 80 dollars."
	setFile := func(file, text string) {
		t.Helper()
		check(os.WriteFile(filepath.Join(repo, "docs", file), []byte("# Reimbursements\n\n"+text+"\n"), 0600))
		git("add", "--", "docs/"+file)
	}
	setFile("policy.md", oldText)
	setFile("reference.md", oldText)
	git("commit", "-m", "Initial authorized document")
	first := git("rev-parse", "HEAD")
	check(service.InstallDocumentRepositories(ctx, memory.DocumentRepositories{"local-docs": {Directory: repo, Tenant: tenant, Space: space}}))
	server := httptest.NewServer(New(service, nil, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	const base = "/api/team-spaces/" + space
	const question = "?purpose=" + purpose
	request := func(method, path, actor string, body any, status int, output any) string {
		t.Helper()
		var input io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			check(err)
			input = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, input)
		check(err)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if actor != "" {
			req.Header.Set("Authorization", "Bearer "+tokens[actor])
		}
		if method == "POST" && strings.HasSuffix(path, "/claims") {
			req.Header.Set("Idempotency-Key", "doc-rehearsal")
		}
		response, err := server.Client().Do(req)
		check(err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != status || response.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s returned status %d, expected %d: %s", method, path, response.StatusCode, status, data)
		}
		if output != nil {
			check(json.Unmarshal(data, output))
		}
		return string(data)
	}
	var workspace memory.TeamSpace
	request("PUT", base, "maintainer", memory.TeamPolicy{Label: "Reimbursement handbook", Purpose: purpose, Active: true}, 200, &workspace)
	for _, role := range []string{"author", "reviewer", "reader"} {
		var member memory.TeamMembership
		request("PUT", base+"/membership", "maintainer", memory.TeamMembership{Actor: role, Purpose: purpose, Role: role,
			Active: true, CanExport: role == "reader", PolicyRev: workspace.PolicyRev}, 200, &member)
		workspace.PolicyRev = member.PolicyRev
	}
	const source = base + "/document-sources/primary"
	request("PUT", source+question, "maintainer", memory.DocumentSourceInput{Repository: "local-docs",
		Branch: "main", Prefixes: []string{"docs"}, Minutes: 30, Audience: "members", Enabled: true}, 200, nil)
	request("POST", source+"/sync"+question, "maintainer", nil, 200, nil)
	var files []memory.DocumentDescriptor
	request("GET", base+"/documents"+question, "author", nil, 200, &files)
	if len(files) != 2 || files[0].Path != "docs/policy.md" {
		t.Fatalf("unexpected document catalog: %+v", files)
	}
	doc := base + "/documents/" + files[0].ID
	var initial memory.DocumentVersion
	request("GET", doc+question, "author", nil, 200, &initial)
	var nomination memory.TeamNomination
	request("POST", doc+"/nominate", "author", memory.DocumentNominationInput{Purpose: purpose, Revision: first,
		Anchor: initial.Paragraphs[0].Anchor, Expires: time.Now().Add(time.Hour)}, 200, &nomination)
	var claim memory.TeamClaim
	request("POST", base+"/claims", "author", memory.TeamClaimInput{Purpose: purpose, Topic: "reimbursement", Applicability: "all staff",
		ValidFrom: time.Now().Add(-time.Minute), NominationIDs: []string{nomination.ID}, GrantRevisions: []uint64{1},
		Sentences: []string{nomination.Excerpt}, EvidenceSpans: []memory.EvidenceSpan{{Nomination: nomination.ID, End: nomination.End}}}, 201, &claim)
	for _, role := range []string{"reviewer", "maintainer"} {
		request("POST", base+"/claims/"+claim.ID+"/votes"+question, role,
			memory.TeamVote{ClaimRev: 1, Decision: "approve", Reason: "Read the original document"}, 200, nil)
	}
	query := memory.TeamQuery{Purpose: purpose, Query: "reimbursement"}
	var recall memory.TeamSearchResult
	request("POST", base+"/context", "reader", query, 200, &recall)
	if len(recall.Hits) != 1 || recall.Hits[0].Sentences[0] != oldText {
		t.Fatal("approved evidence was not assembled into context")
	}
	link := recall.Hits[0].Citations[0].Document.URL
	request("GET", link, "reader", nil, 200, nil)
	request("GET", link, "outsider", nil, 404, nil)
	setFile("policy.md", newText)
	git("commit", "-m", "Update reimbursement threshold")
	request("POST", source+"/sync"+question, "maintainer", nil, 200, nil)
	if os.Getenv("MEMORY_DOCUMENT_BROWSER_OUTPUT") != "" {
		script := filepath.Join("..", "..", "scripts", "documents-browser.cjs")
		browser := exec.CommandContext(ctx, "node", script)
		browser.Env = append(os.Environ(), "MEMORY_DOCUMENT_BROWSER_ORIGIN="+server.URL, "MEMORY_DOCUMENT_BROWSER_READER="+tokens["reader"],
			"MEMORY_DOCUMENT_BROWSER_REVIEWER="+tokens["reviewer"], "MEMORY_DOCUMENT_BROWSER_REVISION="+first)
		output, err := browser.CombinedOutput()
		if err != nil {
			t.Fatalf("document browser: %v\n%s", err, output)
		}
		t.Log(strings.TrimSpace(string(output)))
	}
	request("PUT", source+question, "maintainer", memory.DocumentSourceInput{}, 200, nil)
	for _, suffix := range []string{"/search", "/context", "/export"} {
		var after memory.TeamSearchResult
		request("POST", base+suffix, "reader", query, 200, &after)
		if len(after.Hits) != 0 {
			t.Fatalf("revoked source still returned through %s", suffix)
		}
	}
	request("GET", link, "reader", nil, 404, nil)
	request("GET", link, "reviewer", nil, 404, nil)
	var queue []memory.DocumentImpact
	request("GET", base+"/document-impacts"+question, "reviewer", nil, 200, &queue)
	if len(queue) != 2 || queue[0].Kind != "access-revoked" {
		t.Fatalf("revoked document missing from review queue: %+v", queue)
	}
	audit := base + "/document-impacts/" + queue[0].ID + question
	request("GET", audit, "reader", nil, 403, nil)
	if !strings.Contains(request("GET", audit, "reviewer", nil, 200, nil), oldText) {
		t.Fatal("restricted audit lost the historical source")
	}
	t.Log("MEM-05 verified search, prompt context, export, link and review permissions after source access removal")
}

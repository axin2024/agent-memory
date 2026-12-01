package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPackageSubscriptions(t *testing.T) {
	ctx, s, db, journal, key := openTest(t, "MEMORY_TEST_PACKAGES_DSN")
	f := setupTeam(t, ctx, s, "knowledge")
	f.space("hq", "author")
	district := f
	district.admin = actor(t, ctx, s, f.admin.Tenant, "district-lead", "owner")
	spaces := []string{"north", "south", "west"}
	for _, space := range spaces {
		district.space(space, "author")
	}
	purpose := f.purpose
	dir := t.TempDir()
	if stage := os.Getenv("MEMORY_PACKAGES_BROWSER"); stage != "" {
		dir = filepath.Join(stage, "policy-git")
		noError(t, os.Mkdir(dir, 0700))
	}
	documentTestGit(t, dir, "init", "--initial-branch=main")
	documentTestFile(t, dir, "handbook/limit.md", "# Travel\n\nTravel reimbursement limit is CNY 100.\n")
	initial := documentTestCommit(t, dir, "Publish 100 yuan policy")
	noError(t, s.InstallDocumentRepositories(ctx, DocumentRepositories{"policy-git": {Tenant: f.admin.Tenant, Space: "hq", Directory: dir}}))
	_, err := s.SetDocumentSource(ctx, f.admin, "hq", purpose, "policy", DocumentSourceInput{Repository: "policy-git", Branch: "main", Prefixes: []string{"handbook"}, Minutes: 30, Audience: "members", Enabled: true})
	noError(t, err)
	fromGit := func(ref, prev string) (TeamClaim, TeamNomination) {
		_, e := s.SyncDocumentSource(ctx, f.admin, "hq", purpose, "policy")
		noError(t, e)
		src, e := s.DocumentSourceDetails(ctx, f.admin, "hq", purpose, "policy")
		noError(t, e)
		d := src.Documents[0]
		version, e := s.DocumentVersion(ctx, f.author, "hq", purpose, d.ID, ref, "")
		noError(t, e)
		n, e := s.NominateDocument(ctx, f.author, "hq", d.ID, DocumentNominationInput{Purpose: purpose, Revision: ref, Anchor: version.Paragraphs[0].Anchor, Expires: time.Now().Add(time.Hour)})
		noError(t, e)
		return f.publish(f.create("hq", "expense-"+ref[:8], f.author, f.draft("reimbursement", "Head office", prev, n))), n
	}
	first, nom := fromGit(initial, "")
	items := map[string]string{"expense": first.ID}
	_, err = s.SetRegrant(ctx, f.author, "hq", purpose, nom.ID, 0, true)
	noError(t, err)
	var ruleNom string
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("rule-%d", i)
		n := f.nominate("hq", f.author, id, fmt.Sprintf("Archive rule number %d is active.", i), true)
		c := f.publish(f.create("hq", id, f.author, f.draft(id, "Head office", "", n)))
		items[id] = c.ID
		_, err = s.SetRegrant(ctx, f.author, "hq", purpose, n.ID, 0, i <= 2)
		noError(t, err)
		if i == 1 {
			ruleNom = n.ID
		}
	}
	plan := PackagePlan{Audience: spaces, Items: items}
	preview, err := s.PublishPackage(ctx, f.admin, "hq", purpose, "handbook", plan, true)
	noError(t, err)
	verify(t, len(preview.Items) == 3 && len(preview.Blocked) == 2, "3 eligible from five approved claims")
	_, err = s.PublishPackage(ctx, f.admin, "hq", purpose, "handbook", plan, false)
	verify(t, errors.Is(err, ErrDenied), "forbidden source entered package")
	delete(items, "rule-3")
	delete(items, "rule-4")
	start := make(chan struct{})
	publications := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, e := s.PublishPackage(ctx, f.admin, "hq", purpose, "concurrency", plan, false)
			publications <- e
		}()
	}
	close(start)
	a, b := <-publications, <-publications
	verify(t, (a == nil && errors.Is(b, ErrConflict)) || (b == nil && errors.Is(a, ErrConflict)), "concurrent v1 must publish once")
	pub, err := s.PublishPackage(ctx, f.admin, "hq", purpose, "handbook", plan, false)
	noError(t, err)
	verify(t, pub.Items["expense"].Citations[0].Document.Start == 3, "frozen actual Git paragraph")
	until := time.Now().UTC().Add(45 * time.Minute).Truncate(time.Second)
	ids := map[string]string{}
	search := func(space string, model, export bool, query string) TeamSearchResult {
		res, e := s.SearchTeam(ctx, f.reader, space, TeamQuery{Purpose: purpose, Query: query, Limit: 20, Model: model, Export: export}, nil)
		noError(t, e)
		return res
	}
	for _, sp := range spaces {
		r, e := s.Subscribe(ctx, district.admin, sp, purpose, SubscriptionRequest{Publisher: "hq", Package: "handbook", Items: []string{"expense", "rule-1"}, Search: true, Model: sp != "north", Export: sp != "north", Until: until})
		noError(t, e)
		ids[sp] = r.ID
		verify(t, len(search(sp, false, false, "reimbursement").Hits) == 0, "pending subscription leaked")
		_, e = s.ConfirmSubscription(ctx, district.admin, "hq", purpose, sp, r.ID)
		verify(t, errors.Is(e, ErrMissing) || errors.Is(e, ErrDenied), "consumer confirmed on behalf of HQ")
		_, e = s.ConfirmSubscription(ctx, f.admin, "hq", purpose, sp, r.ID)
		noError(t, e)
		_, e = s.SyncSubscription(ctx, district.admin, sp, purpose, r.ID, SyncPackageInput{Online: true})
		noError(t, e)
	}
	verify(t, len(search("north", false, false, "rule").Hits) == 1 && len(search("north", true, false, "rule").Hits) == 0 && len(search("west", true, false, "rule").Hits) == 1, "per item and positive/negative model permission")
	verify(t, len(search("north", false, true, "rule").Hits) == 0 && len(search("west", false, true, "rule").Hits) == 1, "export independently scoped")
	original := search("north", false, false, "reimbursement").Hits
	verify(t, len(original) == 1 && original[0].Citations[0].Document.Revision == initial, "exact shared citation")
	localNom := district.nominate("north", district.author, "regional-limit", "Travel reimbursement in North is capped at CNY 80.", false)
	local := district.publish(district.create("north", "local-cap", district.author, district.draft("reimbursement", "North only", "", localNom)))
	note := RegionalExplanation{Item: "expense", Basis: local.ID, Until: until.Add(-time.Minute), Region: "north", Question: "Private district question about mileage"}
	draft, err := s.ExplainPackage(ctx, district.author, "north", purpose, ids["north"], note, false)
	noError(t, err)
	vote, err := s.ExplainPackage(ctx, district.reviewer, "north", purpose, ids["north"], draft, true)
	noError(t, err)
	verify(t, vote.Stamp == pub.Items["expense"].Stamp && len(search("north", false, false, "reimbursement").Hits) == 2, "100 HQ plus approved 80 local")
	verify(t, len(search("hq", false, false, "reimbursement").Hits) == 1, "head office sees own basis")
	_, err = s.SyncSubscription(ctx, district.admin, "west", purpose, ids["west"], SyncPackageInput{Online: false})
	noError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE team_subscriptions SET lease_until=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND WHERE tenant=? AND consumer='west'", f.admin.Tenant)
	noError(t, err)
	for _, mode := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		verify(t, len(search("west", mode[0], mode[1], "rule").Hits) == 0, "expired offline lease exposed content")
	}
	documentTestFile(t, dir, "handbook/limit.md", "# Travel\n\nTravel reimbursement limit is CNY 70.\n")
	next := documentTestCommit(t, dir, "Set standard to 70 yuan")
	current, newNom := fromGit(next, first.ID)
	_, err = s.SetRegrant(ctx, f.author, "hq", purpose, newNom.ID, 0, true)
	noError(t, err)
	items["expense"] = current.ID
	plan.Expected = 1
	two, err := s.PublishPackage(ctx, f.admin, "hq", purpose, "handbook", plan, false)
	noError(t, err)
	verify(t, len(two.Changed) == 1 && two.Changed[0] == "expense", "diff contains revised expense only")
	for _, sp := range spaces[:2] {
		_, err = s.SyncSubscription(ctx, district.admin, sp, purpose, ids[sp], SyncPackageInput{Online: true, Notice: 2})
		noError(t, err)
	}
	updated := search("north", false, false, "reimbursement").Hits
	verify(t, len(updated) == 1 && strings.Contains(updated[0].Sentences[0], "70") && updated[0].Citations[0].Document.Revision == next, "regional 80 no longer escapes through local search")
	inbox, err := s.PackageInbox(ctx, district.admin, "north", purpose)
	noError(t, err)
	verify(t, inbox[0].Explanations[0].Status == "review-required", "local conflict flagged")
	coverage, err := s.PackageCoverage(ctx, f.admin, "hq", purpose, "handbook")
	noError(t, err)
	count := 0
	for _, c := range coverage.Subscribers {
		if c.Consumer == "west" {
			verify(t, c.Pending == 1, "only the revised choice is pending")
		}
		if c.Current {
			count++
		}
	}
	verify(t, count == 2 && len(coverage.Subscribers) == 3 && !strings.Contains(encode(coverage), "mileage"), "coverage redacts questions and shows 2/3")
	// Take a real consumer-only SQL snapshot. The publisher retains its independent authority while the subscriber is restored.
	backup := filepath.Join(t.TempDir(), "subscriber.sql")
	bin := os.Getenv("MEMORY_TEST_MYSQL_BIN")
	args := strings.Fields(os.Getenv("MEMORY_TEST_MYSQL_ARGS"))
	verify(t, bin != "" && len(args) > 0 && args[len(args)-1] == "memory_test_packages", "use disposable MySQL client arguments")
	cmd := exec.Command(filepath.Join(bin, "mysqldump"), append(append([]string{}, args[:len(args)-1]...), "--no-create-info", "--replace", "--skip-triggers", "--single-transaction", "--column-statistics=0", args[len(args)-1], "team_subscriptions", "team_subscribed_items", "team_local_explanations")...)
	snapshot, e := cmd.Output()
	noError(t, e)
	noError(t, os.WriteFile(backup, snapshot, 0600))
	delete(items, "expense")
	plan.Expected = 2
	three, err := s.PublishPackage(ctx, f.admin, "hq", purpose, "handbook", plan, false)
	noError(t, err)
	verify(t, len(three.Removed) == 1, "withdrawal diff")
	for _, sp := range spaces {
		_, err = s.SyncSubscription(ctx, district.admin, sp, purpose, ids[sp], SyncPackageInput{Online: true, Notice: 3})
		noError(t, err)
	}
	var cache int
	noError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM team_subscribed_items WHERE item_id='expense'").Scan(&cache))
	verify(t, cache == 0, "withdrawn derivative index purged")
	noError(t, s.Close())
	restore := exec.Command(filepath.Join(bin, "mysql"), args...)
	restore.Stdin = strings.NewReader(string(snapshot))
	out, e := restore.CombinedOutput()
	verify(t, e == nil, "consumer restoration %s %v", out, e)
	s, err = Open(ctx, db, journal, key)
	noError(t, err)
	defer func() {
		if !s.unavailable {
			s.Close()
		}
	}()
	verify(t, len(search("north", false, false, "rule").Hits) == 0, "cold restored consumer must first recheck authority")
	for _, n := range []uint64{3, 1, 3, 2} {
		r, e := s.SyncSubscription(ctx, district.admin, "north", purpose, ids["north"], SyncPackageInput{Online: true, Notice: n})
		noError(t, e)
		verify(t, r.Watermark == 3, "watermark moved backwards")
	}
	verify(t, len(search("north", false, false, "rule").Hits) == 1 && len(search("north", false, false, "reimbursement").Hits) == 0, "restored only remaining authorized entry")
	history, err := s.PackageInbox(ctx, district.reviewer, "north", purpose)
	noError(t, err)
	verify(t, history[0].Explanations[0].Stamp == vote.Stamp && history[0].Explanations[0].Basis == local.ID, "review retains original evidence")
	_, err = s.SetRegrant(ctx, f.author, "hq", purpose, ruleNom, 1, false)
	noError(t, err)
	verify(t, len(search("north", false, false, "rule").Hits) == 0, "direct source withdrawal must take effect before package republish")
	_, err = db.ExecContext(ctx, "UPDATE team_subscriptions SET checked_at=NULL")
	noError(t, err)
	noError(t, s.SyncDueSubscriptions(ctx))
	noError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM team_subscribed_items WHERE consumer='north' AND item_id='rule-1'").Scan(&cache))
	verify(t, cache == 0, "scheduled source reconciliation removed cached item")
	if stage := os.Getenv("MEMORY_PACKAGES_BROWSER"); stage != "" {
		district.s = s
		f.s = s
		regional := district.nominate("north", district.author, "browser-local", "Travel reimbursement in North is capped at CNY 60.", false)
		browserBasis := district.publish(district.create("north", "browser-cap", district.author, district.draft("regional-expense", "North only", "", regional)))
		amended := f.nominate("hq", f.author, "revised-cap", "Travel reimbursement under the revised schedule is CNY 50.", false)
		amendedClaim := f.publish(f.create("hq", "revised-schedule", f.author, f.draft("revised-reimbursement", "Revised schedule", "", amended)))
		_, err = s.SetRegrant(ctx, f.author, "hq", purpose, amended.ID, 0, true)
		noError(t, err)
		h, e := s.Provision(ctx, f.admin.Tenant, f.admin.Actor, "owner", time.Hour)
		noError(t, e)
		n, e := s.Provision(ctx, district.admin.Tenant, district.admin.Actor, "owner", time.Hour)
		noError(t, e)
		rv, e := s.Provision(ctx, f.reviewer.Tenant, f.reviewer.Actor, "owner", time.Hour)
		noError(t, e)
		noError(t, os.WriteFile(filepath.Join(stage, "grants.json"), []byte(encode(map[string]any{"hq": h, "north": n, "reviewer": rv, "claim": current.ID, "replacement": amendedClaim.ID, "basis": browserBasis.ID, "until": until, "revision": next})), 0600))
		noError(t, s.Close())
		for _, entry := range []struct{ src, dst string }{{journal, "journal"}, {filepath.Join(filepath.Dir(journal), "key"), "key"}} {
			b, e := os.ReadFile(entry.src)
			noError(t, e)
			noError(t, os.WriteFile(filepath.Join(stage, entry.dst), b, 0600))
		}
	}
	t.Logf("MEM5-01..08: 5 approved / 3 eligible / 2 selected; 100 + 80 -> 70; 2/3 reached; actual subscriber dump %s; exact Git paragraph %s at line 3", hash(string(snapshot)), next)
}

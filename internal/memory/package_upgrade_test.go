package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Run seed with the V4 source, then resume against each migrated copy of its database and journal.
func TestPackageUpgrade(t *testing.T) {
	dsn := os.Getenv("MEMORY_PACKAGE_OLD_DSN")
	if dsn == "" {
		t.Skip("requires an isolated upgrade database")
	}
	ctx := t.Context()
	dir := os.Getenv("MEMORY_PACKAGE_STAGE")
	phase := os.Getenv("MEMORY_PACKAGE_PHASE")
	verify(t, dir != "" && (phase == "seed" || phase == "resume"), "set upgrade stage and phase")
	db, e := Connect(dsn)
	noError(t, e)
	defer db.Close()
	noError(t, Migrate(ctx, db))
	kp := filepath.Join(dir, "key")
	journal := filepath.Join(dir, "journal")
	if phase == "seed" {
		noError(t, WriteKey(kp))
	}
	key, e := ReadKey(kp)
	noError(t, e)
	if phase == "seed" {
		noError(t, InitJournal(journal, key))
	}
	s, e := Open(ctx, db, journal, key)
	noError(t, e)
	defer s.Close()
	type receipt struct {
		Token, Claim, Nomination string
		Rev                      uint64
	}
	file := filepath.Join(dir, "pending.json")
	sentence := "Approved travel requires a signed regional receipt."
	vote := TeamVote{Decision: "approve", Reason: "Verified original evidence"}
	if phase == "seed" {
		f := setupTeam(t, ctx, s, "upgrade")
		f.space("office", "author")
		n := f.nominate("office", f.author, "signed-receipt", sentence, true)
		c := f.create("office", "travel", f.author, f.draft("travel", "Regional office", "", n))
		vote.ClaimRev = c.Rev
		first, e := s.VoteTeamClaim(ctx, f.reviewer, "office", f.purpose, c.ID, vote)
		noError(t, e)
		verify(t, first.State == "awaiting_review" && len(first.ReviewVotes) == 1, "V4 first vote")
		token, e := s.Provision(ctx, f.admin.Tenant, f.admin.Actor, "owner", time.Hour)
		noError(t, e)
		noError(t, os.WriteFile(file, []byte(encode(receipt{token, c.ID, n.ID, c.Rev})), 0600))
		return
	}
	var r receipt
	b, e := os.ReadFile(file)
	noError(t, e)
	noError(t, json.Unmarshal(b, &r))
	who, e := s.Authenticate(ctx, r.Token)
	noError(t, e)
	c, e := s.TeamClaim(ctx, who, "office", "operations", r.Claim)
	noError(t, e)
	verify(t, c.Rev == r.Rev && len(c.ReviewVotes) == 1 && c.State == "awaiting_review", "V4 vote or state lost")
	vote.ClaimRev = c.Rev
	c, e = s.VoteTeamClaim(ctx, who, "office", "operations", r.Claim, vote)
	noError(t, e)
	verify(t, c.State == "published" && len(c.ReviewVotes) == 2 && len(c.Citations) == 1 && c.Citations[0].Nomination == r.Nomination && c.Sentences[0] == sentence, "second vote changed evidence")
	_, _ = s.VoteTeamClaim(ctx, who, "office", "operations", r.Claim, vote)
	c, e = s.TeamClaim(ctx, who, "office", "operations", r.Claim)
	noError(t, e)
	verify(t, len(c.ReviewVotes) == 2, "replay changed vote count")
	t.Logf("V4 claim %s published with both original-authority votes and evidence %s", r.Claim, r.Nomination)
}

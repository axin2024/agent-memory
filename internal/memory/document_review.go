package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type DocumentVersion struct {
	DocumentDescriptor
	Paragraphs []DocumentParagraph `json:"paragraphs"`
}

type DocumentCitation struct {
	DocumentDescriptor
	Anchor string `json:"anchor"`
	Start  int    `json:"start_line"`
	End    int    `json:"end_line"`
	URL    string `json:"url,omitempty"`
}

type DocumentNominationInput struct {
	Purpose  string    `json:"purpose"`
	Revision string    `json:"revision"`
	Anchor   string    `json:"anchor"`
	Expires  time.Time `json:"expires_at"`
}

func addDocumentCitationDetails(ctx context.Context, tx *sql.Tx, tenant, space, purpose, id string, claim *TeamClaim) error {
	hasDocument := false
	for _, cite := range claim.Citations {
		doc := cite.Document
		if doc == nil {
			continue
		}
		hasDocument = true
		var status string
		err := tx.QueryRowContext(ctx, `SELECT d.source_id,v.document_path,v.digest,j.start_line,j.end_line,g.status
			FROM team_documents d JOIN team_document_sources g ON (g.tenant,g.space_id,g.source_id)=(d.tenant,d.space_id,d.source_id)
			JOIN team_document_versions v ON (v.tenant,v.space_id,v.document_id)=(d.tenant,d.space_id,d.document_id)
			JOIN JSON_TABLE(v.paragraphs,'$[*]' COLUMNS(anchor CHAR(32) PATH '$.anchor',start_line INT PATH '$.start_line',end_line INT PATH '$.end_line')) j
			WHERE d.tenant=? AND d.space_id=? AND d.document_id=? AND g.purpose=? AND v.revision_sha=? AND j.anchor=?`,
			tenant, space, doc.ID, purpose, doc.Revision, doc.Anchor).Scan(&doc.Source, &doc.Path, &doc.Digest, &doc.Start, &doc.End, &status)
		if err != nil {
			return err
		}
		doc.URL = "/api/team-spaces/" + space + "/documents/" + doc.ID + "?purpose=" + purpose + "&revision=" + doc.Revision + "&anchor=" + doc.Anchor
		if status == "offline" || status == "invalid-batch" {
			claim.EvidenceStatus = "source-stale"
		}
	}
	if hasDocument {
		var pending bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_document_impacts WHERE tenant=? AND space_id=? AND claim_id=? AND decision IS NULL)`,
			tenant, space, id).Scan(&pending); err != nil {
			return err
		}
		if pending {
			claim.EvidenceStatus = "review-required"
		}
	}
	return nil
}

// Document-linked evidence inherits the workspace purpose grant and the current source authorization.
const documentNominationAllowed = `NOT EXISTS (SELECT 1 FROM team_document_links l
	JOIN team_documents d ON (d.tenant,d.space_id,d.document_id)=(l.tenant,l.space_id,l.document_id)
	JOIN team_document_sources g ON (g.tenant,g.space_id,g.source_id)=(d.tenant,d.space_id,d.source_id)
	WHERE (l.tenant,l.space_id,l.nomination)=(n.tenant,n.space_id,n.nomination)
	AND (NOT d.is_present OR NOT g.enabled OR g.audience<>'members' OR g.purpose<>n.purpose))`

// Existing approvals keep their immutable citation. New claims require a nomination of the current revision.
const documentNominationCurrent = `NOT EXISTS (SELECT 1 FROM team_document_links link
	JOIN team_documents d ON (d.tenant,d.space_id,d.document_id)=(link.tenant,link.space_id,link.document_id)
	WHERE (link.tenant,link.space_id,link.nomination)=(n.tenant,n.space_id,n.nomination) AND link.revision_sha<>d.revision_sha)`

func (s *Service) DocumentCatalog(ctx context.Context, who Identity, space, purpose string) ([]DocumentDescriptor, error) {
	result := []DocumentDescriptor{}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		access, err := teamAccess(ctx, tx, who, space, purpose, "author", "reviewer", "maintainer")
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT d.document_id,d.source_id,v.document_path,v.revision_sha,v.digest FROM team_documents d
			JOIN team_document_sources g ON (g.tenant,g.space_id,g.source_id)=(d.tenant,d.space_id,d.source_id)
			JOIN team_document_versions v ON (v.tenant,v.space_id,v.document_id,v.revision_sha)=(d.tenant,d.space_id,d.document_id,d.revision_sha)
			WHERE d.tenant=? AND d.space_id=? AND g.purpose=? AND d.is_present AND g.enabled AND (g.audience='members' OR ?)
			ORDER BY d.source_id,v.document_path LIMIT 500`, who.Tenant, space, purpose, access.Role != "author")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var doc DocumentDescriptor
			if err := rows.Scan(&doc.ID, &doc.Source, &doc.Path, &doc.Revision, &doc.Digest); err != nil {
				return err
			}
			result = append(result, doc)
		}
		return rows.Err()
	})
	return result, err
}

func documentVersion(ctx context.Context, tx *sql.Tx, tenant, space, purpose, doc, version string, audit bool) (DocumentVersion, error) {
	result := DocumentVersion{DocumentDescriptor: DocumentDescriptor{ID: doc}}
	var raw []byte
	filter := ` AND d.is_present AND g.enabled`
	if audit {
		filter = ""
	}
	err := tx.QueryRowContext(ctx, `SELECT d.source_id,v.document_path,v.revision_sha,v.digest,v.paragraphs
		FROM team_documents d JOIN team_document_sources g ON (g.tenant,g.space_id,g.source_id)=(d.tenant,d.space_id,d.source_id)
		JOIN team_document_versions v ON (v.tenant,v.space_id,v.document_id)=(d.tenant,d.space_id,d.document_id)
		WHERE d.tenant=? AND d.space_id=? AND g.purpose=? AND d.document_id=? AND v.revision_sha=COALESCE(NULLIF(?,''),d.revision_sha)`+filter,
		tenant, space, purpose, doc, version).Scan(&result.Source, &result.Path, &result.Revision, &result.Digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrMissing
	}
	if err == nil && json.Unmarshal(raw, &result.Paragraphs) != nil {
		err = ErrRecovery
	}
	return result, err
}

func (s *Service) DocumentVersion(ctx context.Context, who Identity, space, purpose, id, revision, anchor string) (DocumentVersion, error) {
	var result DocumentVersion
	if len(id) != 32 || revision != "" && !gitObject.MatchString(revision) || anchor != "" && len(anchor) != 32 {
		return result, ErrInput
	}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		access, err := teamAccess(ctx, tx, who, space, purpose)
		if err != nil {
			return err
		}
		result, err = documentVersion(ctx, tx, who.Tenant, space, purpose, id, revision, false)
		if err != nil {
			return err
		}
		source, err := getDocumentSource(ctx, tx, who.Tenant, space, purpose, result.Source)
		if err != nil {
			return err
		}
		if source.Audience != "members" && !slices.Contains([]string{"reviewer", "maintainer"}, access.Role) {
			return ErrMissing
		}
		if anchor != "" {
			paragraph := paragraphByAnchor(result.Paragraphs, anchor)
			if paragraph == nil {
				return ErrMissing
			}
			if access.Role == "reader" {
				var approved bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_document_links l JOIN team_nominations n
					ON (n.tenant,n.space_id,n.nomination)=(l.tenant,l.space_id,l.nomination)
					JOIN team_claim_evidence e ON (e.tenant,e.space_id,e.nomination)=(l.tenant,l.space_id,l.nomination)
					JOIN team_claims c ON (c.tenant,c.space_id,c.claim_id)=(e.tenant,e.space_id,e.claim_id)
					WHERE l.tenant=? AND l.space_id=? AND l.document_id=? AND l.revision_sha=? AND l.anchor_id=? AND c.purpose=?
					AND c.review_state='published' AND c.valid_from<=UTC_TIMESTAMP(6) AND c.expires>UTC_TIMESTAMP(6)
					AND n.revoked_seq IS NULL AND n.expires>UTC_TIMESTAMP(6))`, who.Tenant, space, id, result.Revision, anchor, purpose).Scan(&approved); err != nil {
					return err
				}
				if !approved {
					return ErrMissing
				}
			}
			result.Paragraphs = []DocumentParagraph{*paragraph}
			return nil
		}
		if !slices.Contains([]string{"author", "reviewer", "maintainer"}, access.Role) {
			return ErrMissing
		}
		return nil
	})
	if err != nil {
		return DocumentVersion{}, err
	}
	return result, nil
}

func (s *Service) NominateDocument(ctx context.Context, who Identity, space, id string, in DocumentNominationInput) (TeamNomination, error) {
	var result TeamNomination
	now := time.Now().UTC().Truncate(time.Microsecond)
	in.Expires = in.Expires.UTC().Truncate(time.Microsecond)
	if len(id) != 32 || !gitObject.MatchString(in.Revision) || len(in.Anchor) != 32 || !in.Expires.After(now) ||
		in.Expires.After(now.Add(365*24*time.Hour)) {
		return result, ErrInput
	}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, in.Purpose, "author", "maintainer"); err != nil {
			return err
		}
		current, err := documentVersion(ctx, tx, who.Tenant, space, in.Purpose, id, "", false)
		if err != nil {
			return err
		}
		source, err := getDocumentSource(ctx, tx, who.Tenant, space, in.Purpose, current.Source)
		if err != nil {
			return err
		}
		if source.Audience != "members" || current.Revision != in.Revision {
			return ErrConflict
		}
		paragraph := paragraphByAnchor(current.Paragraphs, in.Anchor)
		if paragraph == nil {
			return ErrMissing
		}
		statement := strings.Join(strings.Fields(paragraph.Text), " ")
		if !textOK(statement, 750) || sensitive.MatchString(statement) {
			return fmt.Errorf("%w: choose an eligible document paragraph of at most 750 characters", ErrInput)
		}
		sourceHash := hash(strings.Join([]string{who.Tenant, space, in.Purpose, who.Actor, id, in.Revision, in.Anchor}, ":"))
		scope := hash("document-evidence:" + sourceHash)
		nomination := randomID(16)
		result = TeamNomination{ID: nomination, NominationInput: NominationInput{Source: sourceHash, Purpose: in.Purpose,
			GrantRev: 1, Start: 0, End: len(statement), Expires: in.Expires}, Excerpt: statement}
		var revoked sql.NullInt64
		var expires time.Time
		err = tx.QueryRowContext(ctx, `SELECT nomination,expires,revoked_seq FROM team_nominations
			WHERE tenant=? AND space_id=? AND purpose=? AND source_hash=? AND grant_rev=1`,
			who.Tenant, space, in.Purpose, sourceHash).Scan(&nomination, &expires, &revoked)
		if err == nil {
			if revoked.Valid || !expires.After(now) {
				return ErrConflict
			}
			result.ID, result.Expires, result.Replay = nomination, expires, true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO sources(scope_hash,source_hash,digest,app,purpose,session_id,external_id,occurred,expires,kind,statement)
			VALUES(?,?,?,?,?,?,?,?,?,'quotation',?)`, scope, sourceHash, paragraph.Digest, "git-document", in.Purpose, id, in.Anchor, now, in.Expires, statement); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_nominations(tenant,space_id,purpose,nomination,actor,source_scope,source_hash,source_digest,
			grant_rev,start_byte,end_byte,allow_model,expires) VALUES(?,?,?,?,?,?,?,?,1,0,?,FALSE,?)`, who.Tenant, space, in.Purpose,
			result.ID, who.Actor, scope, sourceHash, paragraph.Digest, len(statement), in.Expires); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_document_links VALUES(?,?,?,?,?,?)`,
			who.Tenant, space, result.ID, id, in.Revision, in.Anchor); err != nil {
			return err
		}
		return event(ctx, tx, who.Tenant, s.scope(who.Tenant, who.Actor), "team-document-nominated", result.ID, "applied", 0)
	})
	return result, err
}

type DocumentImpactDecision struct {
	Action    string     `json:"action"`
	Reason    string     `json:"reason"`
	Successor string     `json:"successor_claim_id,omitempty"`
	Actor     string     `json:"actor,omitempty"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
	Evidence  []string   `json:"evidence_revisions,omitempty"`
}

type DocumentImpact struct {
	ID        string                  `json:"impact_id"`
	Claim     string                  `json:"claim_id"`
	Document  string                  `json:"document_id"`
	Previous  string                  `json:"previous_sha"`
	Next      string                  `json:"next_sha,omitempty"`
	Anchor    string                  `json:"anchor"`
	Kind      string                  `json:"kind"`
	Time      time.Time               `json:"created_at"`
	Decision  *DocumentImpactDecision `json:"decision,omitempty"`
	Old       *DocumentVersion        `json:"old_document,omitempty"`
	New       *DocumentVersion        `json:"new_document,omitempty"`
	Contrasts []DocumentVersion       `json:"other_evidence,omitempty"`
	Topic     string                  `json:"topic,omitempty"`
	Sentences []string                `json:"old_claim,omitempty"`
	Votes     []TeamVote              `json:"old_approvals,omitempty"`
}

const documentImpactColumns = `impact_id,claim_id,document_id,previous_sha,next_sha,anchor_id,kind,created,decision`

func scanDocumentImpact(row rowScanner) (DocumentImpact, error) {
	var result DocumentImpact
	var raw []byte
	err := row.Scan(&result.ID, &result.Claim, &result.Document, &result.Previous, &result.Next, &result.Anchor,
		&result.Kind, &result.Time, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrMissing
	}
	if err == nil && len(raw) > 0 && json.Unmarshal(raw, &result.Decision) != nil {
		err = ErrRecovery
	}
	return result, err
}

func (s *Service) DocumentImpacts(ctx context.Context, who Identity, space, purpose string) ([]DocumentImpact, error) {
	result := []DocumentImpact{}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "reviewer", "maintainer"); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+documentImpactColumns+` FROM team_document_impacts
			WHERE tenant=? AND space_id=? AND purpose=? ORDER BY (decision IS NULL) DESC,created DESC,impact_id LIMIT 200`,
			who.Tenant, space, purpose)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			item, err := scanDocumentImpact(rows)
			if err != nil {
				return err
			}
			result = append(result, item)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Service) DocumentImpact(ctx context.Context, who Identity, space, purpose, id string) (DocumentImpact, error) {
	var result DocumentImpact
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "reviewer", "maintainer"); err != nil {
			return err
		}
		item, err := documentImpactDetail(ctx, tx, who.Tenant, space, purpose, id)
		if err != nil {
			return err
		}
		result = item
		return nil
	})
	return result, err
}

func documentImpactDetail(ctx context.Context, tx *sql.Tx, tenant, space, purpose, id string) (DocumentImpact, error) {
	item, err := scanDocumentImpact(tx.QueryRowContext(ctx, `SELECT `+documentImpactColumns+` FROM team_document_impacts
		WHERE tenant=? AND space_id=? AND purpose=? AND impact_id=?`, tenant, space, purpose, id))
	if err != nil {
		return item, err
	}
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT topic,content FROM team_claims WHERE tenant=? AND space_id=? AND claim_id=?`,
		tenant, space, item.Claim).Scan(&item.Topic, &raw); err != nil {
		return item, err
	}
	if len(raw) != 0 && json.Unmarshal(raw, &item.Sentences) != nil {
		return item, ErrRecovery
	}
	old, err := documentVersion(ctx, tx, tenant, space, purpose, item.Document, item.Previous, true)
	if err != nil {
		return item, err
	}
	previous := paragraphByAnchor(old.Paragraphs, item.Anchor)
	old.Paragraphs = nil
	if previous != nil {
		old.Paragraphs = []DocumentParagraph{*previous}
	}
	item.Old = &old
	if item.Kind == "modified" {
		next, err := documentVersion(ctx, tx, tenant, space, purpose, item.Document, item.Next, true)
		if err != nil {
			return item, err
		}
		current := paragraphByAnchor(next.Paragraphs, item.Anchor)
		next.Paragraphs = nil
		if current != nil {
			next.Paragraphs = []DocumentParagraph{*current}
			if previous != nil && previous.Title != "" {
				item.Contrasts, err = documentContrasts(ctx, tx, tenant, space, purpose, item.Document, *current)
				if err != nil {
					return item, err
				}
			}
		}
		item.New = &next
	}
	rows, err := tx.QueryContext(ctx, `SELECT actor,decision,reason,created FROM team_votes WHERE tenant=? AND space_id=? AND claim_id=? ORDER BY created,actor`,
		tenant, space, item.Claim)
	if err != nil {
		return item, err
	}
	defer rows.Close()
	for rows.Next() {
		var vote TeamVote
		if err := rows.Scan(&vote.Actor, &vote.Decision, &vote.Reason, &vote.Decided); err != nil {
			return item, err
		}
		item.Votes = append(item.Votes, vote)
	}
	return item, rows.Err()
}

func documentContrasts(ctx context.Context, tx *sql.Tx, tenant, space, purpose, document string, current DocumentParagraph) ([]DocumentVersion, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.document_id,d.source_id,v.document_path,v.revision_sha,v.digest,j.anchor,j.heading,j.paragraph_index,
		j.start_line,j.end_line,j.paragraph_text,j.digest
		FROM team_documents d JOIN team_document_sources g ON (g.tenant,g.space_id,g.source_id)=(d.tenant,d.space_id,d.source_id)
		JOIN team_document_versions v ON (v.tenant,v.space_id,v.document_id,v.revision_sha)=(d.tenant,d.space_id,d.document_id,d.revision_sha)
		JOIN JSON_TABLE(v.paragraphs,'$[*]' COLUMNS(anchor CHAR(32) PATH '$.anchor',heading VARCHAR(240) PATH '$.heading',
			paragraph_index INT PATH '$.index',start_line INT PATH '$.start_line',end_line INT PATH '$.end_line',
			paragraph_text TEXT PATH '$.text',digest CHAR(64) PATH '$.sha256')) j
		WHERE d.tenant=? AND d.space_id=? AND g.purpose=? AND d.document_id<>? AND d.is_present AND g.enabled
		AND j.heading=? AND j.paragraph_index=? AND j.digest<>? ORDER BY v.document_path,d.document_id LIMIT 12`,
		tenant, space, purpose, document, current.Title, current.Index, current.Digest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DocumentVersion{}
	for rows.Next() {
		var doc DocumentVersion
		var paragraph DocumentParagraph
		if err := rows.Scan(&doc.ID, &doc.Source, &doc.Path, &doc.Revision, &doc.Digest,
			&paragraph.Anchor, &paragraph.Title, &paragraph.Index, &paragraph.Start, &paragraph.End, &paragraph.Text, &paragraph.Digest); err != nil {
			return nil, err
		}
		doc.Paragraphs = []DocumentParagraph{paragraph}
		result = append(result, doc)
	}
	return result, rows.Err()
}

func (s *Service) ResolveDocumentImpact(ctx context.Context, who Identity, space, purpose, id string, in DocumentImpactDecision) (DocumentImpact, error) {
	var result DocumentImpact
	if !textOK(in.Reason, 300) || !slices.Contains([]string{"keep", "replace", "merge", "withdraw"}, in.Action) {
		return result, ErrInput
	}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "reviewer", "maintainer"); err != nil {
			return err
		}
		item, err := documentImpactDetail(ctx, tx, who.Tenant, space, purpose, id)
		if err != nil {
			return err
		}
		if item.Decision != nil {
			if item.Decision.Actor == who.Actor && item.Decision.Action == in.Action && item.Decision.Successor == in.Successor && item.Decision.Reason == in.Reason {
				result = item
				return nil
			}
			return ErrConflict
		}
		claim, err := teamClaimView(ctx, tx, who.Tenant, space, purpose, item.Claim, true)
		if err != nil {
			return err
		}
		if claim.Author == who.Actor {
			return ErrDenied
		}
		proof := []string{item.Document + "@" + item.Previous}
		if item.Next != "" {
			proof = append(proof, item.Document+"@"+item.Next)
		}
		for _, alternate := range item.Contrasts {
			proof = append(proof, alternate.ID+"@"+alternate.Revision)
		}
		switch in.Action {
		case "keep":
			if item.Kind != "modified" || claim.State != "published" || in.Successor != "" {
				return ErrConflict
			}
		case "replace", "merge":
			if len(in.Successor) != 32 {
				return ErrInput
			}
			next, err := teamClaimView(ctx, tx, who.Tenant, space, purpose, in.Successor, false)
			if err != nil {
				return err
			}
			if next.State != "published" || next.Supersedes != item.Claim {
				return ErrConflict
			}
			docs := map[string]bool{}
			useNew := item.Kind != "modified"
			for _, cite := range next.Citations {
				if cite.Document != nil {
					docs[cite.Document.ID] = true
					proof = append(proof, cite.Document.ID+"@"+cite.Document.Revision)
					useNew = useNew || cite.Document.ID == item.Document && cite.Document.Revision == item.Next && cite.Document.Anchor == item.Anchor
				}
			}
			if !useNew || in.Action == "merge" && len(docs) < 2 {
				return ErrConflict
			}
		case "withdraw":
			if in.Successor != "" || claim.State == "superseded" {
				return ErrConflict
			}
			if _, err := tx.ExecContext(ctx, `UPDATE team_claims SET review_state='withdrawn',review_reason='reviewed-source-withdrawal',
				review_queue=FALSE WHERE tenant=? AND space_id=? AND claim_id=?`, who.Tenant, space, item.Claim); err != nil {
				return err
			}
			if err := clearDocumentClaimIndexes(ctx, tx, who.Tenant, space, item.Claim); err != nil {
				return err
			}
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		slices.Sort(proof)
		proof = slices.Compact(proof)
		in.Actor, in.DecidedAt, in.Evidence = who.Actor, &now, proof
		if _, err := tx.ExecContext(ctx, `UPDATE team_document_impacts SET decision=? WHERE tenant=? AND space_id=? AND impact_id=?`,
			encode(in), who.Tenant, space, id); err != nil {
			return err
		}
		item.Decision = &in
		result = item
		return event(ctx, tx, who.Tenant, s.scope(who.Tenant, who.Actor), "team-document-reviewed", id, in.Action, 0)
	})
	return result, err
}

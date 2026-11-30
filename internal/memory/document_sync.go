package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

type DocumentSourceInput struct {
	Repository string   `json:"repository"`
	Branch     string   `json:"branch"`
	Prefixes   []string `json:"prefixes"`
	Minutes    int      `json:"interval_minutes"`
	Audience   string   `json:"audience"`
	Enabled    bool     `json:"enabled"`
}

type DocumentSource struct {
	DocumentSourceInput
	ID          string               `json:"source_id"`
	Cursor      string               `json:"last_success_sha,omitempty"`
	LastSuccess *time.Time           `json:"last_success_at,omitempty"`
	LastAttempt *time.Time           `json:"last_attempt_at,omitempty"`
	Status      string               `json:"status"`
	Documents   []DocumentDescriptor `json:"documents,omitempty"`
	Runs        []DocumentSync       `json:"runs,omitempty"`
}

type DocumentDescriptor struct {
	ID       string `json:"document_id"`
	Source   string `json:"source_id"`
	Path     string `json:"path"`
	Revision string `json:"revision"`
	Digest   string `json:"sha256,omitempty"`
}

type DocumentChange struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	From string `json:"previous_path,omitempty"`
	ID   string `json:"document_id"`
}

type DocumentSync struct {
	ID       string           `json:"run_id"`
	Previous string           `json:"previous_sha,omitempty"`
	Revision string           `json:"revision_sha,omitempty"`
	Status   string           `json:"status"`
	Changes  []DocumentChange `json:"changes"`
	Counts   map[string]int   `json:"counts"`
	Actor    string           `json:"actor"`
	Time     time.Time        `json:"created_at"`
}

type boundDocumentSource struct {
	Tenant, Space, Purpose, Controller string
	DocumentSource
}

const documentSourceColumns = `tenant,space_id,purpose,controller,source_id,repository,branch,prefixes,interval_minutes,audience,
	enabled,cursor_sha,last_success,last_attempt,status`

type rowScanner interface{ Scan(...any) error }

func scanDocumentSource(row rowScanner) (boundDocumentSource, error) {
	var result boundDocumentSource
	var prefixes []byte
	err := row.Scan(&result.Tenant, &result.Space, &result.Purpose, &result.Controller, &result.ID, &result.Repository,
		&result.Branch, &prefixes, &result.Minutes, &result.Audience, &result.Enabled, &result.Cursor,
		&result.LastSuccess, &result.LastAttempt, &result.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrMissing
	}
	if err == nil && json.Unmarshal(prefixes, &result.Prefixes) != nil {
		err = ErrRecovery
	}
	return result, err
}

func getDocumentSource(ctx context.Context, tx *sql.Tx, tenant, space, purpose, source string) (boundDocumentSource, error) {
	return scanDocumentSource(tx.QueryRowContext(ctx, `SELECT `+documentSourceColumns+` FROM team_document_sources
		WHERE tenant=? AND space_id=? AND purpose=? AND source_id=?`, tenant, space, purpose, source))
}

func (s *Service) documentTransaction(ctx context.Context, fn func(*sql.Tx) error) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	return s.tx(ctx, fn)
}

func (s *Service) InstallDocumentRepositories(ctx context.Context, repos DocumentRepositories) error {
	return s.documentTransaction(ctx, func(tx *sql.Tx) error {
		s.documentRepos = maps.Clone(repos)
		rows, err := tx.QueryContext(ctx, `SELECT `+documentSourceColumns+` FROM team_document_sources WHERE enabled`)
		if err != nil {
			return err
		}
		var invalid []boundDocumentSource
		for rows.Next() {
			source, err := scanDocumentSource(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if _, allowed := s.allowedDocumentRepo(source); !allowed {
				invalid = append(invalid, source)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, source := range invalid {
			if _, err = s.revokeDocumentSource(ctx, tx, source, "system"); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) allowedDocumentRepo(source boundDocumentSource) (DocumentRepository, bool) {
	repo, found := s.documentRepos[source.Repository]
	return repo, found && repo.Tenant == source.Tenant && repo.Space == source.Space
}

func (s *Service) SetDocumentSource(ctx context.Context, who Identity, space, purpose, id string, in DocumentSourceInput) (DocumentSource, error) {
	result := DocumentSource{ID: id, DocumentSourceInput: in}
	if !validID(id) || in.Enabled && (!validID(in.Repository) || !safeBranch(in.Branch) || len(in.Prefixes) == 0 ||
		len(in.Prefixes) > 20 || in.Minutes < 1 || in.Minutes > 10080 || !slices.Contains([]string{"members", "reviewers"}, in.Audience)) {
		return result, ErrInput
	}
	for _, prefix := range in.Prefixes {
		if !safeDocumentPath(prefix) {
			return result, ErrInput
		}
	}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "maintainer"); err != nil {
			return err
		}
		old, err := getDocumentSource(ctx, tx, who.Tenant, space, purpose, id)
		if !in.Enabled {
			if err != nil {
				return err
			}
			if old.Enabled {
				if _, err := s.revokeDocumentSource(ctx, tx, old, who.Actor); err != nil {
					return err
				}
			}
			old, err = getDocumentSource(ctx, tx, who.Tenant, space, purpose, id)
			result = old.DocumentSource
			return err
		}
		proposed := boundDocumentSource{Tenant: who.Tenant, Space: space, Purpose: purpose, Controller: who.Actor, DocumentSource: result}
		if _, allowed := s.allowedDocumentRepo(proposed); !allowed {
			return ErrDenied
		}
		if errors.Is(err, ErrMissing) {
			if _, err = tx.ExecContext(ctx, `INSERT INTO team_document_sources(tenant,space_id,source_id,purpose,repository,branch,
				prefixes,interval_minutes,audience,enabled,controller) VALUES(?,?,?,?,?,?,?,?,?,TRUE,?)`, who.Tenant, space, id, purpose,
				in.Repository, in.Branch, encode(in.Prefixes), in.Minutes, in.Audience, who.Actor); err != nil {
				return err
			}
		} else {
			if err != nil {
				return err
			}
			if !old.Enabled || old.Repository != in.Repository || old.Branch != in.Branch || old.Audience != in.Audience ||
				!slices.Equal(old.Prefixes, in.Prefixes) {
				return ErrConflict
			}
			if _, err = tx.ExecContext(ctx, `UPDATE team_document_sources SET interval_minutes=?,controller=? WHERE tenant=? AND space_id=? AND source_id=?`,
				in.Minutes, who.Actor, who.Tenant, space, id); err != nil {
				return err
			}
		}
		old, err = getDocumentSource(ctx, tx, who.Tenant, space, purpose, id)
		result = old.DocumentSource
		if err != nil {
			return err
		}
		return event(ctx, tx, who.Tenant, s.scope(who.Tenant, who.Actor), "team-document-source", id, "configured", 0)
	})
	return result, err
}

func (s *Service) DocumentSources(ctx context.Context, who Identity, space, purpose string) ([]DocumentSource, error) {
	result := []DocumentSource{}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "reviewer", "maintainer"); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+documentSourceColumns+` FROM team_document_sources
			WHERE tenant=? AND space_id=? AND purpose=? ORDER BY source_id LIMIT 200`, who.Tenant, space, purpose)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			source, err := scanDocumentSource(rows)
			if err != nil {
				return err
			}
			result = append(result, source.DocumentSource)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Service) DocumentSourceDetails(ctx context.Context, who Identity, space, purpose, id string) (DocumentSource, error) {
	var result DocumentSource
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "reviewer", "maintainer"); err != nil {
			return err
		}
		source, err := getDocumentSource(ctx, tx, who.Tenant, space, purpose, id)
		if err != nil {
			return err
		}
		result = source.DocumentSource
		documents, err := currentDocuments(ctx, tx, source)
		if err != nil {
			return err
		}
		for _, doc := range documents {
			result.Documents = append(result.Documents, doc.DocumentDescriptor)
		}
		rows, err := tx.QueryContext(ctx, `SELECT run_id,previous_sha,revision_sha,status,counts,changes,actor,created FROM team_document_syncs
			WHERE tenant=? AND space_id=? AND source_id=? ORDER BY created DESC,run_id LIMIT 50`, who.Tenant, space, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var run DocumentSync
			var counts, changes []byte
			if err := rows.Scan(&run.ID, &run.Previous, &run.Revision, &run.Status, &counts, &changes, &run.Actor, &run.Time); err != nil {
				return err
			}
			if json.Unmarshal(counts, &run.Counts) != nil || json.Unmarshal(changes, &run.Changes) != nil {
				return ErrRecovery
			}
			result.Runs = append(result.Runs, run)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Service) SyncDocumentSource(ctx context.Context, who Identity, space, purpose, id string) (DocumentSync, error) {
	var source boundDocumentSource
	var repo DocumentRepository
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "maintainer"); err != nil {
			return err
		}
		var err error
		source, err = getDocumentSource(ctx, tx, who.Tenant, space, purpose, id)
		if err == nil {
			repo, _ = s.allowedDocumentRepo(source)
		}
		return err
	})
	if err != nil {
		return DocumentSync{}, err
	}
	return s.syncDocumentSource(ctx, source, repo, &who)
}

// SyncDueDocuments refreshes a bounded number of connected sources per worker cycle.
func (s *Service) SyncDueDocuments(ctx context.Context) error {
	var due []boundDocumentSource
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT `+documentSourceColumns+` FROM team_document_sources d WHERE enabled
			AND (last_attempt IS NULL OR TIMESTAMPADD(MINUTE,interval_minutes,last_attempt)<=UTC_TIMESTAMP(6))
			AND EXISTS (SELECT 1 FROM team_purposes p WHERE (p.tenant,p.space_id,p.purpose)=(d.tenant,d.space_id,d.purpose) AND p.active)
			AND EXISTS (SELECT 1 FROM team_memberships m WHERE (m.tenant,m.space_id,m.purpose,m.actor)=(d.tenant,d.space_id,d.purpose,d.controller)
				AND m.role='maintainer' AND `+activeTeamMember+`)
			ORDER BY last_attempt,tenant,space_id,source_id LIMIT 8`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			source, err := scanDocumentSource(rows)
			if err != nil {
				return err
			}
			due = append(due, source)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, source := range due {
		s.mu.RLock()
		repo, _ := s.allowedDocumentRepo(source)
		s.mu.RUnlock()
		if _, err := s.syncDocumentSource(ctx, source, repo, nil); err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrDenied) {
			return err
		}
	}
	return nil
}

func newDocumentRun(source boundDocumentSource, actor, revision, status string) DocumentSync {
	return DocumentSync{ID: randomID(16), Previous: source.Cursor, Revision: revision, Status: status, Actor: actor,
		Changes: []DocumentChange{}, Counts: map[string]int{}, Time: time.Now().UTC().Truncate(time.Microsecond)}
}

func writeDocumentRun(ctx context.Context, tx *sql.Tx, source boundDocumentSource, result DocumentSync) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO team_document_syncs VALUES(?,?,?,?,?,?,?,?,?,?,?)`, source.Tenant, source.Space, source.ID,
		result.ID, result.Previous, result.Revision, result.Status, encode(result.Counts), encode(result.Changes), result.Actor, result.Time)
	if err != nil {
		return err
	}
	success := result.Status == "synced" || result.Status == "unchanged"
	_, err = tx.ExecContext(ctx, `UPDATE team_document_sources SET last_attempt=?,status=?,last_success=IF(?,?,last_success),
		cursor_sha=IF(?,?,cursor_sha) WHERE tenant=? AND space_id=? AND source_id=?`, result.Time, result.Status,
		success, result.Time, success, result.Revision, source.Tenant, source.Space, source.ID)
	return err
}

func (s *Service) syncDocumentSource(ctx context.Context, source boundDocumentSource, repo DocumentRepository, who *Identity) (DocumentSync, error) {
	if !source.Enabled {
		return DocumentSync{}, ErrDenied
	}
	var readErr error
	var revision string
	var files []documentFile
	if repo.Directory != "" {
		readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		revision, files, readErr = documentSnapshot(readCtx, repo, source.Branch, source.Prefixes, source.Cursor)
		cancel()
	}
	actor := "system"
	if who != nil {
		actor = who.Actor
	}
	result := newDocumentRun(source, actor, revision, "synced")
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		current, err := getDocumentSource(ctx, tx, source.Tenant, source.Space, source.Purpose, source.ID)
		if err != nil {
			return err
		}
		sameAttempt := current.LastAttempt == nil && source.LastAttempt == nil ||
			current.LastAttempt != nil && source.LastAttempt != nil && current.LastAttempt.Equal(*source.LastAttempt)
		if !current.Enabled || current.Cursor != source.Cursor || !sameAttempt {
			return ErrConflict
		}
		if who != nil {
			if _, err := teamAccess(ctx, tx, *who, source.Space, source.Purpose, "maintainer"); err != nil {
				return err
			}
		} else {
			var allowed bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_memberships m JOIN team_purposes p
				ON (p.tenant,p.space_id,p.purpose)=(m.tenant,m.space_id,m.purpose) WHERE m.tenant=? AND m.space_id=? AND m.purpose=?
				AND m.actor=? AND m.role='maintainer' AND p.active AND `+activeTeamMember+`)`,
				current.Tenant, current.Space, current.Purpose, current.Controller).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return ErrDenied
			}
		}
		if bound, allowed := s.allowedDocumentRepo(current); !allowed || errors.Is(readErr, ErrDenied) {
			result, err = s.revokeDocumentSource(ctx, tx, current, actor)
			return err
		} else if bound != repo {
			return ErrConflict
		}
		if readErr != nil {
			result.Status = "offline"
			if errors.Is(readErr, ErrInput) {
				result.Status = "invalid-batch"
			}
		} else if revision == source.Cursor {
			result.Status = "unchanged"
		} else if err := s.applyDocumentSnapshot(ctx, tx, current, files, &result); err != nil {
			return err
		}
		return writeDocumentRun(ctx, tx, current, result)
	})
	return result, err
}

type currentDocument struct {
	DocumentDescriptor
	Blob string
}

func currentDocuments(ctx context.Context, tx *sql.Tx, source boundDocumentSource) ([]currentDocument, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.document_id,d.source_id,d.document_path,d.revision_sha,d.blob_sha,v.digest
		FROM team_documents d JOIN team_document_versions v
		ON (v.tenant,v.space_id,v.document_id,v.revision_sha)=(d.tenant,d.space_id,d.document_id,d.revision_sha)
		WHERE d.tenant=? AND d.space_id=? AND d.source_id=? AND d.is_present ORDER BY d.document_path`, source.Tenant, source.Space, source.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []currentDocument{}
	for rows.Next() {
		var doc currentDocument
		if err := rows.Scan(&doc.ID, &doc.Source, &doc.Path, &doc.Revision, &doc.Blob, &doc.Digest); err != nil {
			return nil, err
		}
		result = append(result, doc)
	}
	return result, rows.Err()
}

func (s *Service) applyDocumentSnapshot(ctx context.Context, tx *sql.Tx, source boundDocumentSource, files []documentFile, result *DocumentSync) error {
	docs, err := currentDocuments(ctx, tx, source)
	if err != nil {
		return err
	}
	paths := map[string]documentFile{}
	prior := map[string]currentDocument{}
	removed := map[string][]currentDocument{}
	added := map[string]int{}
	for _, file := range files {
		paths[file.Path] = file
	}
	for _, old := range docs {
		prior[old.Path] = old
		if _, present := paths[old.Path]; !present {
			removed[old.Blob] = append(removed[old.Blob], old)
		}
	}
	for _, file := range files {
		if _, exists := prior[file.Path]; !exists {
			added[file.Blob]++
		}
	}
	for _, file := range files {
		old := prior[file.Path]
		kind := "modified"
		if old.Blob == file.Blob {
			delete(prior, file.Path)
			continue
		}
		if old.ID == "" {
			if candidates := removed[file.Blob]; len(candidates) == 1 && added[file.Blob] == 1 {
				old, kind = candidates[0], "renamed"
			} else {
				kind = "added"
				old.ID = randomID(16)
				if _, err := tx.ExecContext(ctx, `INSERT INTO team_documents VALUES(?,?,?,?,?,?,?,TRUE)`, source.Tenant, source.Space, old.ID,
					source.ID, file.Path, result.Revision, file.Blob); err != nil {
					return err
				}
			}
		}
		delete(prior, old.Path)
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_document_versions VALUES(?,?,?,?,?,?,?)
			ON DUPLICATE KEY UPDATE digest=digest`, source.Tenant, source.Space, old.ID, result.Revision, file.Path, file.Digest,
			encode(file.Paragraphs)); err != nil {
			return err
		}
		if kind != "added" {
			if _, err := tx.ExecContext(ctx, `UPDATE team_documents SET document_path=?,revision_sha=?,blob_sha=? WHERE tenant=? AND space_id=? AND document_id=?`,
				file.Path, result.Revision, file.Blob, source.Tenant, source.Space, old.ID); err != nil {
				return err
			}
			if kind == "modified" {
				if err := queueDocumentImpacts(ctx, tx, source, old.ID, result.Revision, kind, file.Paragraphs); err != nil {
					return err
				}
			}
		}
		change := DocumentChange{Kind: kind, Path: file.Path, ID: old.ID}
		if kind == "renamed" {
			change.From = old.Path
		}
		result.Changes = append(result.Changes, change)
		result.Counts[kind]++
	}
	for _, old := range docs {
		if _, missing := prior[old.Path]; !missing {
			continue
		}
		if err := queueDocumentImpacts(ctx, tx, source, old.ID, result.Revision, "deleted", nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_documents SET is_present=FALSE WHERE tenant=? AND space_id=? AND document_id=?`,
			source.Tenant, source.Space, old.ID); err != nil {
			return err
		}
		result.Changes = append(result.Changes, DocumentChange{Kind: "deleted", Path: old.Path, ID: old.ID})
		result.Counts["deleted"]++
	}
	return nil
}

func (s *Service) revokeDocumentSource(ctx context.Context, tx *sql.Tx, source boundDocumentSource, actor string) (DocumentSync, error) {
	result := newDocumentRun(source, actor, "", "access-revoked")
	docs, err := currentDocuments(ctx, tx, source)
	if err != nil {
		return result, err
	}
	for _, doc := range docs {
		if err := queueDocumentImpacts(ctx, tx, source, doc.ID, "", "access-revoked", nil); err != nil {
			return result, err
		}
		result.Changes = append(result.Changes, DocumentChange{Kind: "access-revoked", Path: doc.Path, ID: doc.ID})
		result.Counts["access-revoked"]++
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_document_sources SET enabled=FALSE WHERE tenant=? AND space_id=? AND source_id=?`,
		source.Tenant, source.Space, source.ID); err != nil {
		return result, err
	}
	return result, writeDocumentRun(ctx, tx, source, result)
}

func queueDocumentImpacts(ctx context.Context, tx *sql.Tx, source boundDocumentSource, document, revision, kind string, paragraphs []DocumentParagraph) error {
	rows, err := tx.QueryContext(ctx, `SELECT c.claim_id,l.nomination,l.revision_sha,l.anchor_id,v.paragraphs FROM team_document_links l
		JOIN team_nominations n ON (n.tenant,n.space_id,n.nomination)=(l.tenant,l.space_id,l.nomination)
		JOIN team_document_versions v ON (v.tenant,v.space_id,v.document_id,v.revision_sha)=(l.tenant,l.space_id,l.document_id,l.revision_sha)
		JOIN team_claims c ON (c.tenant,c.space_id)=(l.tenant,l.space_id)
		AND EXISTS (SELECT 1 FROM team_claim_evidence e WHERE (e.tenant,e.space_id,e.nomination,e.claim_id)=(l.tenant,l.space_id,l.nomination,c.claim_id))
		WHERE l.tenant=? AND l.space_id=? AND l.document_id=? AND c.purpose=? AND c.review_state IN ('published','awaiting_review')
		AND n.revoked_seq IS NULL AND n.expires>UTC_TIMESTAMP(6)`, source.Tenant, source.Space, document, source.Purpose)
	if err != nil {
		return err
	}
	type affected struct{ claim, nomination, previous, anchor string }
	items := []affected{}
	for rows.Next() {
		var item affected
		var raw []byte
		if err := rows.Scan(&item.claim, &item.nomination, &item.previous, &item.anchor, &raw); err != nil {
			rows.Close()
			return err
		}
		if kind == "modified" {
			var old []DocumentParagraph
			if json.Unmarshal(raw, &old) != nil {
				rows.Close()
				return ErrRecovery
			}
			if before, after := paragraphByAnchor(old, item.anchor), paragraphByAnchor(paragraphs, item.anchor); before != nil && after != nil && before.Digest == after.Digest {
				continue
			}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range items {
		key := hash(strings.Join([]string{document, item.claim, item.nomination, revision, kind}, ":"))[:32]
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_document_impacts
			(tenant,space_id,impact_id,purpose,claim_id,nomination,document_id,previous_sha,next_sha,anchor_id,kind)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE impact_id=impact_id`,
			source.Tenant, source.Space, key, source.Purpose, item.claim, item.nomination, document, item.previous, revision, item.anchor, kind); err != nil {
			return err
		}
		if kind != "modified" {
			if err := clearDocumentClaimIndexes(ctx, tx, source.Tenant, source.Space, item.claim); err != nil {
				return err
			}
		}
	}
	return nil
}

func clearDocumentClaimIndexes(ctx context.Context, tx *sql.Tx, tenant, space, claim string) error {
	for _, table := range []string{"team_search_terms", "team_vectors"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE tenant=? AND space_id=? AND claim_id=?", tenant, space, claim); err != nil {
			return err
		}
	}
	return nil
}

func paragraphByAnchor(paragraphs []DocumentParagraph, anchor string) *DocumentParagraph {
	for _, paragraph := range paragraphs {
		if paragraph.Anchor == anchor {
			return &paragraph
		}
	}
	return nil
}

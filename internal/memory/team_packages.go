package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Publication keys outlive a claim revision, allowing a subscription to name an item once.
type PackagePlan struct {
	Expected uint64            `json:"expected"`
	Audience []string          `json:"audience"`
	Items    map[string]string `json:"items"`
}
type PackageItem struct {
	Claim     string         `json:"claim"`
	Stamp     string         `json:"stamp"`
	Sentences []string       `json:"sentences"`
	Citations []TeamCitation `json:"citations"`
}
type KnowledgePackage struct {
	ID        string                 `json:"id"`
	Publisher string                 `json:"publisher"`
	Purpose   string                 `json:"purpose"`
	Version   uint64                 `json:"version"`
	Audience  []string               `json:"audience"`
	Items     map[string]PackageItem `json:"items"`
	Blocked   map[string]string      `json:"blocked,omitempty"`
	Added     []string               `json:"added,omitempty"`
	Changed   []string               `json:"changed,omitempty"`
	Removed   []string               `json:"removed,omitempty"`
}

func packageHead(ctx context.Context, tx *sql.Tx, tenant, publisher, id string) (KnowledgePackage, error) {
	var p KnowledgePackage
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT snapshot FROM team_package_versions WHERE tenant=? AND publisher=? AND package_id=? ORDER BY version DESC LIMIT 1", tenant, publisher, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrMissing
	}
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	return p, err
}

// Only the original nominator can grant derivative use. Every cited passage must allow it.
func (s *Service) SetRegrant(ctx context.Context, who Identity, space, purpose, nom string, expected uint64, allow bool) (uint64, error) {
	var revision uint64
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose); err != nil {
			return err
		}
		var actor string
		err := tx.QueryRowContext(ctx, "SELECT actor FROM team_nominations WHERE tenant=? AND space_id=? AND purpose=? AND nomination=? AND revoked_seq IS NULL AND expires>UTC_TIMESTAMP(6)", who.Tenant, space, purpose, nom).Scan(&actor)
		if errors.Is(err, sql.ErrNoRows) || err == nil && actor != who.Actor {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(revision),0) FROM team_regrant_rights WHERE tenant=? AND space_id=? AND nomination=?", who.Tenant, space, nom).Scan(&revision); err != nil {
			return err
		}
		if expected != revision {
			return ErrConflict
		}
		revision++
		_, err = tx.ExecContext(ctx, "INSERT INTO team_regrant_rights VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE allowed=?,revision=?", who.Tenant, space, nom, allow, who.Actor, revision, allow, revision)
		return err
	})
	return revision, err
}
func shareable(ctx context.Context, tx *sql.Tx, tenant, space, purpose, id string, model bool) (TeamClaim, string, error) {
	var active bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM team_purposes WHERE tenant=? AND space_id=? AND purpose=? AND active)", tenant, space, purpose).Scan(&active); err != nil {
		return TeamClaim{}, "", err
	}
	if !active {
		return TeamClaim{}, "", ErrDenied
	}
	c, err := teamClaimView(ctx, tx, tenant, space, purpose, id, false)
	if err != nil {
		return c, "", err
	}
	if c.State != "published" || len(c.Citations) == 0 || c.EvidenceStatus == "review-required" {
		return c, "", ErrDenied
	}
	revisions := map[string]uint64{}
	for _, ref := range c.Citations {
		var rev uint64
		err = tx.QueryRowContext(ctx, "SELECT r.revision FROM team_regrant_rights r JOIN team_nominations n USING(tenant,space_id,nomination) WHERE r.tenant=? AND r.space_id=? AND r.nomination=? AND r.allowed AND (NOT ? OR n.allow_model)", tenant, space, ref.Nomination, model).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return c, "", ErrDenied
		}
		if err != nil {
			return c, "", err
		}
		revisions[ref.Nomination] = rev
	}
	return c, hash(encode([]any{c.ID, c.Rev, c.Sentences, c.Citations, revisions})), nil
}
func (s *Service) PublishPackage(ctx context.Context, who Identity, space, purpose, id string, in PackagePlan, preview bool) (KnowledgePackage, error) {
	p := KnowledgePackage{ID: id, Publisher: space, Purpose: purpose, Version: in.Expected + 1, Audience: in.Audience, Items: map[string]PackageItem{}, Blocked: map[string]string{}}
	if !validID(id) || len(in.Items) > 64 || len(in.Audience) > 64 {
		return p, ErrInput
	}
	for _, a := range in.Audience {
		if !validID(a) || a == space {
			return p, ErrInput
		}
	}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "maintainer"); err != nil {
			return err
		}
		prev, err := packageHead(ctx, tx, who.Tenant, space, id)
		if err != nil && !errors.Is(err, ErrMissing) {
			return err
		}
		if prev.Version != in.Expected || prev.Version > 0 && prev.Purpose != purpose {
			return ErrConflict
		}
		for name, claim := range in.Items {
			if !validID(name) || !validID(claim) {
				return ErrInput
			}
			c, stamp, err := shareable(ctx, tx, who.Tenant, space, purpose, claim, false)
			if errors.Is(err, ErrDenied) || errors.Is(err, ErrMissing) {
				p.Blocked[name] = "source-not-regrantable"
				continue
			}
			if err != nil {
				return err
			}
			p.Items[name] = PackageItem{Claim: c.ID, Stamp: stamp, Sentences: c.Sentences, Citations: c.Citations}
			if old, ok := prev.Items[name]; !ok {
				p.Added = append(p.Added, name)
			} else if old.Stamp != stamp {
				p.Changed = append(p.Changed, name)
			}
		}
		for name := range prev.Items {
			if _, ok := p.Items[name]; !ok {
				p.Removed = append(p.Removed, name)
			}
		}
		slices.Sort(p.Added)
		slices.Sort(p.Changed)
		slices.Sort(p.Removed)
		if preview {
			return nil
		}
		if len(p.Blocked) > 0 {
			return ErrDenied
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO team_package_versions(tenant,publisher,package_id,version,purpose,snapshot,actor) VALUES(?,?,?,?,?,?,?)", who.Tenant, space, id, p.Version, purpose, encode(p), who.Actor)
		return err
	})
	return p, err
}

type SubscriptionRequest struct {
	Publisher string    `json:"publisher"`
	Package   string    `json:"package"`
	Items     []string  `json:"items"`
	Search    bool      `json:"search"`
	Model     bool      `json:"model"`
	Export    bool      `json:"export"`
	Until     time.Time `json:"until"`
}
type Subscription struct {
	ID        string              `json:"id"`
	Consumer  string              `json:"consumer"`
	Purpose   string              `json:"purpose"`
	Grant     SubscriptionRequest `json:"grant"`
	Confirmed string              `json:"confirmed_by,omitempty"`
	Online    bool                `json:"online"`
	Watermark uint64              `json:"watermark"`
	Lease     *time.Time          `json:"lease,omitempty"`
	session   string
}

func readSubscription(ctx context.Context, tx *sql.Tx, tenant, consumer, id string) (Subscription, error) {
	r := Subscription{ID: id, Consumer: consumer}
	var b []byte
	err := tx.QueryRowContext(ctx, "SELECT purpose,request_json,COALESCE(confirmed_by,''),online,watermark,lease_until,COALESCE(session_id,'') FROM team_subscriptions WHERE tenant=? AND consumer=? AND sub_id=?", tenant, consumer, id).Scan(&r.Purpose, &b, &r.Confirmed, &r.Online, &r.Watermark, &r.Lease, &r.session)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrMissing
	}
	if err == nil {
		err = json.Unmarshal(b, &r.Grant)
	}
	return r, err
}
func (s *Service) Subscribe(ctx context.Context, who Identity, consumer, purpose string, in SubscriptionRequest) (Subscription, error) {
	var result Subscription
	if !validID(in.Publisher) || !validID(in.Package) || in.Publisher == consumer || len(in.Items) == 0 || len(in.Items) > 64 || !in.Until.After(time.Now()) || !in.Search && !in.Model && !in.Export {
		return result, ErrInput
	}
	slices.Sort(in.Items)
	in.Items = slices.Compact(in.Items)
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, consumer, purpose, "maintainer"); err != nil {
			return err
		}
		p, err := packageHead(ctx, tx, who.Tenant, in.Publisher, in.Package)
		if err != nil {
			return err
		}
		if !slices.Contains(p.Audience, consumer) {
			return ErrMissing
		}
		for _, name := range in.Items {
			if _, ok := p.Items[name]; !ok {
				return ErrInput
			}
		}
		var existing string
		err = tx.QueryRowContext(ctx, "SELECT sub_id FROM team_subscriptions WHERE tenant=? AND consumer=? AND purpose=? AND publisher=? AND package_id=?", who.Tenant, consumer, purpose, in.Publisher, in.Package).Scan(&existing)
		if err == nil {
			result, err = readSubscription(ctx, tx, who.Tenant, consumer, existing)
			if err == nil && encode(result.Grant) != encode(in) {
				return ErrConflict
			}
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id := randomID(16)
		_, err = tx.ExecContext(ctx, "INSERT INTO team_subscriptions(tenant,consumer,sub_id,purpose,publisher,package_id,request_json) VALUES(?,?,?,?,?,?,?)", who.Tenant, consumer, id, purpose, in.Publisher, in.Package, encode(in))
		if err != nil {
			return err
		}
		result, err = readSubscription(ctx, tx, who.Tenant, consumer, id)
		return err
	})
	return result, err
}
func (s *Service) ConfirmSubscription(ctx context.Context, who Identity, publisher, purpose, consumer, id string) (Subscription, error) {
	var result Subscription
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, publisher, purpose, "maintainer"); err != nil {
			return err
		}
		r, err := readSubscription(ctx, tx, who.Tenant, consumer, id)
		if err != nil {
			return err
		}
		if r.Grant.Publisher != publisher {
			return ErrMissing
		}
		p, err := packageHead(ctx, tx, who.Tenant, publisher, r.Grant.Package)
		if err != nil {
			return err
		}
		if p.Purpose != purpose || !slices.Contains(p.Audience, consumer) || !r.Grant.Until.After(time.Now()) {
			return ErrDenied
		}
		_, err = tx.ExecContext(ctx, "UPDATE team_subscriptions SET confirmed_by=COALESCE(confirmed_by,?) WHERE tenant=? AND consumer=? AND sub_id=?", who.Actor, who.Tenant, consumer, id)
		if err != nil {
			return err
		}
		result, err = readSubscription(ctx, tx, who.Tenant, consumer, id)
		return err
	})
	return result, err
}

type SyncPackageInput struct {
	Online bool   `json:"online"`
	Notice uint64 `json:"notice,omitempty"`
}

func (s *Service) SyncSubscription(ctx context.Context, who Identity, consumer, purpose, id string, in SyncPackageInput) (Subscription, error) {
	var result Subscription
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, consumer, purpose, "maintainer"); err != nil {
			return err
		}
		r, err := readSubscription(ctx, tx, who.Tenant, consumer, id)
		if err != nil {
			return err
		}
		if r.Purpose != purpose || r.Confirmed == "" {
			return ErrDenied
		}
		if err = s.applySubscription(ctx, tx, who.Tenant, r, in); err != nil {
			return err
		}
		result, err = readSubscription(ctx, tx, who.Tenant, consumer, id)
		return err
	})
	return result, err
}

// The bilateral grant is durable. A server cycle renews only connected, confirmed subscriptions.
func (s *Service) SyncDueSubscriptions(ctx context.Context) error {
	return s.documentTransaction(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT tenant,consumer,sub_id FROM team_subscriptions WHERE confirmed_by IS NOT NULL AND online AND (checked_at IS NULL OR checked_at < UTC_TIMESTAMP(6)-INTERVAL 12 SECOND OR session_id<>?) ORDER BY checked_at,tenant,consumer,sub_id LIMIT 64", s.packageSession)
		if err != nil {
			return err
		}
		var due [][3]string
		for rows.Next() {
			var key [3]string
			if err = rows.Scan(&key[0], &key[1], &key[2]); err != nil {
				rows.Close()
				return err
			}
			due = append(due, key)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, key := range due {
			r, err := readSubscription(ctx, tx, key[0], key[1], key[2])
			if err != nil {
				return err
			}
			if err = s.applySubscription(ctx, tx, key[0], r, SyncPackageInput{Online: true}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) applySubscription(ctx context.Context, tx *sql.Tx, tenant string, r Subscription, in SyncPackageInput) error {
	consumer, id := r.Consumer, r.ID
	var err error
	keys := []any{tenant, consumer, id}
	if !in.Online {
		_, err = tx.ExecContext(ctx, "UPDATE team_subscriptions SET online=FALSE WHERE tenant=? AND consumer=? AND sub_id=?", keys...)
	} else {
		p, e := packageHead(ctx, tx, tenant, r.Grant.Publisher, r.Grant.Package)
		if e != nil {
			return e
		}
		if p.Version < r.Watermark || in.Notice > p.Version {
			return ErrConflict
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM team_subscribed_items WHERE tenant=? AND consumer=? AND sub_id=?", keys...); err != nil {
			return err
		}
		if slices.Contains(p.Audience, consumer) && r.Grant.Until.After(time.Now()) {
			for _, name := range r.Grant.Items {
				it, ok := p.Items[name]
				if !ok {
					continue
				}
				c, stamp, e := shareable(ctx, tx, tenant, p.Publisher, p.Purpose, it.Claim, false)
				if errors.Is(e, ErrMissing) || errors.Is(e, ErrDenied) || c.EvidenceStatus == "source-stale" {
					continue
				}
				if e != nil {
					return e
				}
				if stamp != it.Stamp {
					continue
				}
				if _, e = tx.ExecContext(ctx, "INSERT INTO team_subscribed_items VALUES(?,?,?,?,?,?,?)", tenant, consumer, id, name, p.Version, it.Claim, stamp); e != nil {
					return e
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE team_subscriptions SET online=TRUE,watermark=?,lease_until=LEAST(UTC_TIMESTAMP(6)+INTERVAL 60 SECOND,?),session_id=?,checked_at=UTC_TIMESTAMP(6) WHERE tenant=? AND consumer=? AND sub_id=?", p.Version, r.Grant.Until.UTC(), s.packageSession, tenant, consumer, id)
	}
	return err
}

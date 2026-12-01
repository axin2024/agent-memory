package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

type PackageOrigin struct {
	Publisher    string `json:"publisher"`
	Package      string `json:"package"`
	Version      uint64 `json:"version"`
	Subscription string `json:"subscription"`
	Item         string `json:"item"`
	Region       string `json:"region,omitempty"`
}
type RegionalExplanation struct {
	Item     string    `json:"item"`
	Revision uint64    `json:"revision"`
	Basis    string    `json:"basis"`
	Region   string    `json:"region"`
	Until    time.Time `json:"until"`
	Question string    `json:"question"`
	Stamp    string    `json:"stamp,omitempty"`
	Author   string    `json:"author,omitempty"`
	Reviewer string    `json:"reviewer,omitempty"`
	Status   string    `json:"status,omitempty"`
}
type Coverage struct {
	Grant     SubscriptionRequest `json:"grant"`
	Consumer  string              `json:"consumer"`
	ID        string              `json:"subscription"`
	Watermark uint64              `json:"watermark"`
	Online    bool                `json:"online"`
	Confirmed bool                `json:"confirmed"`
	Current   bool                `json:"current"`
	Pending   int                 `json:"pending"`
}
type PackageSummary struct {
	KnowledgePackage
	Subscribers []Coverage `json:"subscribers,omitempty"`
}

// Catalog only returns field names before bilateral authorization. Source text comes through checked search.
type PackageListing struct {
	Publisher string   `json:"publisher"`
	Package   string   `json:"package"`
	Version   uint64   `json:"version"`
	Items     []string `json:"items"`
}

func (s *Service) PackageCatalog(ctx context.Context, who Identity, space, purpose string) ([]PackageListing, error) {
	out := []PackageListing{}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT p.snapshot FROM team_package_versions p JOIN (SELECT publisher,package_id,MAX(version) AS version FROM team_package_versions WHERE tenant=? GROUP BY publisher,package_id) h USING(publisher,package_id,version) WHERE p.tenant=? AND (p.publisher=? AND p.purpose=? OR JSON_CONTAINS(p.snapshot->'$.audience',JSON_QUOTE(?))) ORDER BY p.publisher,p.package_id LIMIT 200", who.Tenant, who.Tenant, space, purpose, space)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b []byte
			var p KnowledgePackage
			if err = rows.Scan(&b); err != nil {
				return err
			}
			if err = json.Unmarshal(b, &p); err != nil {
				return err
			}
			v := PackageListing{Publisher: p.Publisher, Package: p.ID, Version: p.Version}
			for k := range p.Items {
				v.Items = append(v.Items, k)
			}
			slices.Sort(v.Items)
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}
func (s *Service) PackageCoverage(ctx context.Context, who Identity, space, purpose, id string) (PackageSummary, error) {
	var result PackageSummary
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "maintainer"); err != nil {
			return err
		}
		p, err := packageHead(ctx, tx, who.Tenant, space, id)
		if err != nil {
			return err
		}
		if p.Purpose != purpose {
			return ErrMissing
		}
		result.KnowledgePackage = p
		for name, it := range p.Items {
			it.Sentences = nil
			it.Citations = nil
			result.Items[name] = it
		}
		// The publisher sees counts, never a consumer's saved questions or local evidence.
		rows, err := tx.QueryContext(ctx, "SELECT consumer,sub_id,watermark,online,confirmed_by IS NOT NULL,request_json FROM team_subscriptions WHERE tenant=? AND publisher=? AND package_id=?", who.Tenant, space, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		grants := map[string]SubscriptionRequest{}
		for rows.Next() {
			var c Coverage
			var b []byte
			if err = rows.Scan(&c.Consumer, &c.ID, &c.Watermark, &c.Online, &c.Confirmed, &b); err != nil {
				return err
			}
			var g SubscriptionRequest
			if err = json.Unmarshal(b, &g); err != nil {
				return err
			}
			c.Current = c.Confirmed && c.Watermark == p.Version
			c.Grant = g
			grants[c.ID] = g
			result.Subscribers = append(result.Subscribers, c)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for i, c := range result.Subscribers {
			for _, name := range grants[c.ID].Items {
				var cached string
				err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(stamp),'') FROM team_subscribed_items WHERE tenant=? AND consumer=? AND sub_id=? AND item_id=?", who.Tenant, c.Consumer, c.ID, name).Scan(&cached)
				if err != nil {
					return err
				}
				desired := ""
				if it, ok := p.Items[name]; ok && slices.Contains(p.Audience, c.Consumer) && grants[c.ID].Until.After(time.Now()) {
					_, stamp, e := shareable(ctx, tx, who.Tenant, space, purpose, it.Claim, false)
					if e != nil && !errors.Is(e, ErrMissing) && !errors.Is(e, ErrDenied) {
						return e
					}
					if e == nil && stamp == it.Stamp {
						desired = stamp
					}
				}
				if desired != cached {
					result.Subscribers[i].Pending++
				}
			}
		}
		return nil
	})
	return result, err
}

type PackageInbox struct {
	Subscription
	Explanations []RegionalExplanation `json:"explanations"`
}

func subscriptionIDs(ctx context.Context, tx *sql.Tx, tenant, consumer, purpose string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT sub_id FROM team_subscriptions WHERE tenant=? AND consumer=? AND purpose=? ORDER BY sub_id", tenant, consumer, purpose)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func explanations(ctx context.Context, tx *sql.Tx, tenant, consumer, id string) ([]RegionalExplanation, error) {
	rows, err := tx.QueryContext(ctx, "SELECT item_id,revision,stamp,basis_claim,region,until_at,author,COALESCE(reviewer,''),question FROM team_local_explanations WHERE tenant=? AND consumer=? AND sub_id=? ORDER BY item_id,revision DESC", tenant, consumer, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegionalExplanation{}
	for rows.Next() {
		var n RegionalExplanation
		if err = rows.Scan(&n.Item, &n.Revision, &n.Stamp, &n.Basis, &n.Region, &n.Until, &n.Author, &n.Reviewer, &n.Question); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Service) PackageInbox(ctx context.Context, who Identity, space, purpose string) ([]PackageInbox, error) {
	out := []PackageInbox{}
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamAccess(ctx, tx, who, space, purpose, "maintainer", "reviewer", "author"); err != nil {
			return err
		}
		ids, err := subscriptionIDs(ctx, tx, who.Tenant, space, purpose)
		if err != nil {
			return err
		}
		for _, id := range ids {
			r, err := readSubscription(ctx, tx, who.Tenant, space, id)
			if err != nil {
				return err
			}
			notes, err := explanations(ctx, tx, who.Tenant, space, id)
			if err != nil {
				return err
			}
			p, err := packageHead(ctx, tx, who.Tenant, r.Grant.Publisher, r.Grant.Package)
			if err != nil {
				return err
			}
			for i, n := range notes {
				it := p.Items[n.Item]
				sourceOK := false
				if it.Stamp == n.Stamp && it.Claim != "" {
					_, stamp, e := shareable(ctx, tx, who.Tenant, p.Publisher, p.Purpose, it.Claim, false)
					if e != nil && !errors.Is(e, ErrMissing) && !errors.Is(e, ErrDenied) {
						return e
					}
					sourceOK = e == nil && stamp == n.Stamp
				}
				switch {
				case !sourceOK || !slices.Contains(p.Audience, space):
					notes[i].Status = "review-required"
				case !n.Until.After(time.Now()):
					notes[i].Status = "expired"
				case n.Reviewer == "":
					notes[i].Status = "pending"
				default:
					notes[i].Status = "approved"
				}
			}
			out = append(out, PackageInbox{Subscription: r, Explanations: notes})
		}
		return nil
	})
	return out, err
}
func (s *Service) ExplainPackage(ctx context.Context, who Identity, space, purpose, id string, in RegionalExplanation, approve bool) (RegionalExplanation, error) {
	var result RegionalExplanation
	err := s.documentTransaction(ctx, func(tx *sql.Tx) error {
		roles := []string{"maintainer", "author"}
		if approve {
			roles = []string{"maintainer", "reviewer"}
		}
		if _, err := teamAccess(ctx, tx, who, space, purpose, roles...); err != nil {
			return err
		}
		r, err := readSubscription(ctx, tx, who.Tenant, space, id)
		if err != nil {
			return err
		}
		if r.Purpose != purpose || r.Confirmed == "" || !r.Online || r.session != s.packageSession || !r.Grant.Until.After(time.Now()) {
			return ErrDenied
		}
		p, err := packageHead(ctx, tx, who.Tenant, r.Grant.Publisher, r.Grant.Package)
		if err != nil {
			return err
		}
		it, ok := p.Items[in.Item]
		if !ok || !slices.Contains(r.Grant.Items, in.Item) || !slices.Contains(p.Audience, space) || p.Version != r.Watermark {
			return ErrConflict
		}
		_, stamp, err := shareable(ctx, tx, who.Tenant, p.Publisher, p.Purpose, it.Claim, false)
		if err != nil {
			return err
		}
		if stamp != it.Stamp {
			return ErrConflict
		}
		notes, err := explanations(ctx, tx, who.Tenant, space, id)
		if err != nil {
			return err
		}
		var old RegionalExplanation
		for _, n := range notes {
			if n.Item == in.Item {
				old = n
				break
			}
		}
		if old.Revision != in.Revision {
			return ErrConflict
		}
		if approve {
			if old.Revision == 0 || old.Stamp != it.Stamp || old.Author == who.Actor || !old.Until.After(time.Now()) {
				return ErrDenied
			}
			if old.Reviewer != "" && old.Reviewer != who.Actor {
				return ErrConflict
			}
			in = old
			in.Reviewer = who.Actor
		} else if !validID(in.Region) || !in.Until.After(time.Now()) || in.Until.After(r.Grant.Until) || !textOK(in.Question, 800) {
			return ErrInput
		}
		basis, err := teamClaimView(ctx, tx, who.Tenant, space, purpose, in.Basis, false)
		if err != nil {
			return err
		}
		if basis.State != "published" || basis.EvidenceStatus == "review-required" {
			return ErrDenied
		}
		if approve {
			_, err = tx.ExecContext(ctx, "UPDATE team_local_explanations SET reviewer=? WHERE tenant=? AND consumer=? AND sub_id=? AND item_id=? AND revision=?", who.Actor, who.Tenant, space, id, in.Item, in.Revision)
		} else {
			in.Revision++
			in.Stamp = it.Stamp
			in.Author = who.Actor
			in.Reviewer = ""
			_, err = tx.ExecContext(ctx, "INSERT INTO team_local_explanations VALUES(?,?,?,?,?,?,?,?,?,?,NULL,?)", who.Tenant, space, id, in.Item, in.Revision, in.Stamp, in.Basis, in.Region, in.Until.UTC(), who.Actor, in.Question)
		}
		result = in
		return err
	})
	return result, err
}
func packageMatches(query string, c TeamClaim) bool {
	text := strings.ToLower(strings.Join(c.Sentences, " ") + " " + c.Topic + " " + c.Applicability)
	for _, term := range termsForIndex(query, 12) {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}
func (s *Service) subscribedHits(ctx context.Context, tx *sql.Tx, who Identity, space string, in TeamQuery) ([]TeamHit, error) {
	ids, err := subscriptionIDs(ctx, tx, who.Tenant, space, in.Purpose)
	if err != nil {
		return nil, err
	}
	var hits []TeamHit
	for _, id := range ids {
		r, err := readSubscription(ctx, tx, who.Tenant, space, id)
		if err != nil {
			return nil, err
		}
		if r.Confirmed == "" || r.session != s.packageSession || !r.Grant.Until.After(time.Now()) || !r.Online && (r.Lease == nil || !r.Lease.After(time.Now())) {
			continue
		}
		if in.Model && !r.Grant.Model || in.Export && !r.Grant.Export || !in.Model && !in.Export && !r.Grant.Search {
			continue
		}
		p, err := packageHead(ctx, tx, who.Tenant, r.Grant.Publisher, r.Grant.Package)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(p.Audience, space) {
			continue
		}
		notes, err := explanations(ctx, tx, who.Tenant, space, id)
		if err != nil {
			return nil, err
		}
		for _, key := range r.Grant.Items {
			item, ok := p.Items[key]
			if !ok {
				continue
			}
			var version uint64
			err = tx.QueryRowContext(ctx, "SELECT version FROM team_subscribed_items WHERE tenant=? AND consumer=? AND sub_id=? AND item_id=? AND stamp=?", who.Tenant, space, id, key, item.Stamp).Scan(&version)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			c, stamp, err := shareable(ctx, tx, who.Tenant, p.Publisher, p.Purpose, item.Claim, in.Model)
			if errors.Is(err, ErrMissing) || errors.Is(err, ErrDenied) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if stamp != item.Stamp || c.ValidFrom.After(in.AsOf) || c.EvidenceStatus == "source-stale" && (r.Lease == nil || !r.Lease.After(time.Now())) {
				continue
			}
			origin := PackageOrigin{Publisher: p.Publisher, Package: p.ID, Subscription: id, Version: version, Item: key}
			if packageMatches(in.Query, c) {
				hits = append(hits, TeamHit{TeamClaim: c, Explanation: "订阅的总部依据", Score: 1, Origin: &origin})
			}
			for _, n := range notes {
				if n.Item != key {
					continue
				}
				if n.Stamp != stamp || n.Reviewer == "" || !n.Until.After(time.Now()) || in.Region != "" && in.Region != n.Region {
					break
				}
				local, e := teamClaimView(ctx, tx, who.Tenant, space, in.Purpose, n.Basis, false)
				if errors.Is(e, ErrMissing) {
					break
				}
				if e != nil {
					return nil, e
				}
				if local.State == "published" && local.EvidenceStatus != "review-required" && !local.ValidFrom.After(in.AsOf) && packageMatches(in.Query, local) {
					allowed := true
					if in.Model {
						for _, cite := range local.Citations {
							var grant bool
							if e = tx.QueryRowContext(ctx, "SELECT allow_model FROM team_nominations WHERE tenant=? AND space_id=? AND nomination=?", who.Tenant, space, cite.Nomination).Scan(&grant); e != nil {
								return nil, e
							}
							allowed = allowed && grant
						}
					}
					if allowed {
						regional := origin
						regional.Region = n.Region
						hits = append(hits, TeamHit{TeamClaim: local, Explanation: "已复核的地区补充", Score: 1, Origin: &regional})
					}
				}
				break
			}
		}
	}
	return hits, nil
}

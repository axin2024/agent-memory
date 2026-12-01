package web

import (
	"net/http"

	"github.com/axin2024/agent-memory/internal/memory"
)

func (e Endpoint) packageRoutes(bind func(string, teamRoute)) {
	const base = "/api/team-spaces/{space}"
	s := e.service
	type endpoint struct{ space, purpose, id string }
	get := func(r *http.Request) endpoint {
		return endpoint{r.PathValue("space"), r.URL.Query().Get("purpose"), r.PathValue("id")}
	}
	bind("GET "+base+"/packages", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return s.PackageCatalog(r.Context(), who, p.space, p.purpose)
	})
	bind("PUT "+base+"/regrant/{id}", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return input(w, r, func(in struct {
			Expected uint64 `json:"expected"`
			Allowed  bool   `json:"allowed"`
		}) (any, error) {
			rev, err := s.SetRegrant(r.Context(), who, p.space, p.purpose, p.id, in.Expected, in.Allowed)
			return map[string]uint64{"revision": rev}, err
		})
	})
	for _, action := range []string{"preview", "publish"} {
		bind("POST "+base+"/packages/{id}/"+action, func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
			p := get(r)
			return input(w, r, func(in memory.PackagePlan) (any, error) {
				return s.PublishPackage(r.Context(), who, p.space, p.purpose, p.id, in, action == "preview")
			})
		})
	}
	bind("GET "+base+"/packages/{id}/coverage", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return s.PackageCoverage(r.Context(), who, p.space, p.purpose, p.id)
	})
	bind("GET "+base+"/subscriptions", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return s.PackageInbox(r.Context(), who, p.space, p.purpose)
	})
	bind("POST "+base+"/subscriptions", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return input(w, r, func(in memory.SubscriptionRequest) (any, error) {
			return s.Subscribe(r.Context(), who, p.space, p.purpose, in)
		})
	})
	bind("POST "+base+"/subscriptions/{id}/confirm", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return input(w, r, func(in struct {
			Consumer string `json:"consumer"`
		}) (any, error) {
			return s.ConfirmSubscription(r.Context(), who, p.space, p.purpose, in.Consumer, p.id)
		})
	})
	bind("POST "+base+"/subscriptions/{id}/sync", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		p := get(r)
		return input(w, r, func(in memory.SyncPackageInput) (any, error) {
			return s.SyncSubscription(r.Context(), who, p.space, p.purpose, p.id, in)
		})
	})
	for _, action := range []string{"explain", "review"} {
		bind("POST "+base+"/subscriptions/{id}/"+action, func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
			p := get(r)
			return input(w, r, func(in memory.RegionalExplanation) (any, error) {
				return s.ExplainPackage(r.Context(), who, p.space, p.purpose, p.id, in, action == "review")
			})
		})
	}
}

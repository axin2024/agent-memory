package web

import (
	"net/http"

	"github.com/axin2024/agent-memory/internal/memory"
)

func (e Endpoint) documentRoutes(bind func(string, teamRoute)) {
	const base = "/api/team-spaces/{space}"
	s := e.service
	space := func(r *http.Request) string { return r.PathValue("space") }
	id := func(r *http.Request) string { return r.PathValue("id") }
	purpose := func(r *http.Request) string { return r.URL.Query().Get("purpose") }
	bind("GET "+base+"/document-sources", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return s.DocumentSources(r.Context(), who, space(r), purpose(r))
	})
	bind("PUT "+base+"/document-sources/{id}", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return input(w, r, func(in memory.DocumentSourceInput) (any, error) {
			return s.SetDocumentSource(r.Context(), who, space(r), purpose(r), id(r), in)
		})
	})
	bind("GET "+base+"/document-sources/{id}", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return s.DocumentSourceDetails(r.Context(), who, space(r), purpose(r), id(r))
	})
	bind("POST "+base+"/document-sources/{id}/sync", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		ctx, cancel := teamMaintenance(w, r)
		defer cancel()
		return s.SyncDocumentSource(ctx, who, space(r), purpose(r), id(r))
	})
	bind("GET "+base+"/documents", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return s.DocumentCatalog(r.Context(), who, space(r), purpose(r))
	})
	bind("GET "+base+"/documents/{id}", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		values := r.URL.Query()
		return s.DocumentVersion(r.Context(), who, space(r), purpose(r), id(r), values.Get("revision"), values.Get("anchor"))
	})
	bind("POST "+base+"/documents/{id}/nominate", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return input(w, r, func(in memory.DocumentNominationInput) (any, error) {
			return s.NominateDocument(r.Context(), who, space(r), id(r), in)
		})
	})
	bind("GET "+base+"/document-impacts", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return s.DocumentImpacts(r.Context(), who, space(r), purpose(r))
	})
	bind("GET "+base+"/document-impacts/{id}", func(_ http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return s.DocumentImpact(r.Context(), who, space(r), purpose(r), id(r))
	})
	bind("POST "+base+"/document-impacts/{id}", func(w http.ResponseWriter, r *http.Request, who memory.Identity) (any, error) {
		return input(w, r, func(in memory.DocumentImpactDecision) (any, error) {
			return s.ResolveDocumentImpact(r.Context(), who, space(r), purpose(r), id(r), in)
		})
	})
}

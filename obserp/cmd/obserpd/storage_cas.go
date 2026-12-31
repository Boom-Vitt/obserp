package main

import (
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

type casStatsResponse struct {
	OrgID        string  `json:"org_id"`
	Driver       string  `json:"driver"`
	Initialized  bool    `json:"initialized"`
	StoredFiles  int64   `json:"stored_files"`
	UniqueNames  int64   `json:"unique_names"`
	UniqueChunks int64   `json:"unique_chunks"`
	PackCount    int64   `json:"pack_count"`
	LogicalBytes int64   `json:"logical_bytes"`
	StoredBytes  int64   `json:"stored_bytes"`
	DedupRatio   float64 `json:"dedup_ratio"`
}

func (rt *daemonRuntime) handleStorageCASStats(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.now().UTC(), "")
	if !ok {
		return
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "CAS storage statistics require an owner or admin role.",
		})
		return
	}

	// Strictly scoped to the authenticated actor's org_id; query parameters are never trusted.
	orgID := strings.TrimSpace(actor.OrgID())
	emptyResp := casStatsResponse{
		OrgID:       orgID,
		Driver:      cas.DriverName(),
		Initialized: false,
		DedupRatio:  1.0,
	}

	if strings.TrimSpace(rt.casRoot) == "" {
		rpcutil.WriteJSON(w, http.StatusOK, emptyResp)
		return
	}
	orgDir, err := cas.OrgRepoDir(rt.casRoot, orgID)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_org",
			"message": "Unable to resolve organisation storage scope.",
		})
		return
	}

	// Zero side-effect on GET: never create directories or initialize index.db on a read request.
	if _, statErr := os.Stat(filepath.Join(orgDir, "index.db")); statErr != nil {
		if os.IsNotExist(statErr) {
			rpcutil.WriteJSON(w, http.StatusOK, emptyResp)
			return
		}
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{
			"error":   "storage_unavailable",
			"message": "Unable to inspect CAS storage.",
		})
		return
	}

	repo, err := cas.Open(orgDir)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{
			"error":   "storage_unavailable",
			"message": "Unable to open CAS storage.",
		})
		return
	}
	defer func() { _ = repo.Close() }()

	st, err := repo.Stats(ctx)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{
			"error":   "storage_unavailable",
			"message": "Unable to read CAS storage statistics.",
		})
		return
	}
	dedupRatio := st.DedupRatio
	if st.StoredBytes == 0 && dedupRatio == 0 {
		dedupRatio = 1.0
	}
	// Round to 2 decimal places so JSON float mantissas never emit 15-digit runs that trip phiguard.
	dedupRatio = math.Round(dedupRatio*100) / 100
	rpcutil.WriteJSON(w, http.StatusOK, casStatsResponse{
		OrgID:        orgID,
		Driver:       cas.DriverName(),
		Initialized:  true,
		StoredFiles:  st.Files,
		UniqueNames:  st.UniqueNames,
		UniqueChunks: st.UniqueChunks,
		PackCount:    st.PackCount,
		LogicalBytes: st.LogicalBytes,
		StoredBytes:  st.StoredBytes,
		DedupRatio:   dedupRatio,
	})
}

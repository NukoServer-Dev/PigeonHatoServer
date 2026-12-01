package routers

import (
	"encoding/json"
	"net/http"
	"pigeonhato/models"
)

func RegisterMatching() {
	http.HandleFunc("/api/matching", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")

		w.WriteHeader(http.StatusOK)
		if err := json.NewEncoder(w).Encode(models.HealthAPIResp{
			Status: "ok",
		}); err != nil {
			http.Error(w, "エラーが発生しました。", http.StatusInternalServerError)
		}
	})
}

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/joho/godotenv"

	"pigeonhato/models"
)

func main() {
	if err := godotenv.Load(); err != nil {
		log.Println(".env file not found, using system environment variables")
	}

	addr := os.Getenv("ADDR")

	http.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")

		w.WriteHeader(http.StatusOK)
		if err := json.NewEncoder(w).Encode(models.HealthAPIResp{
			Status: "ok",
		}); err != nil {
			http.Error(w, "エラーが発生しました。", http.StatusInternalServerError)
		}
	})

	fmt.Println("Server Start Up........")

	log.Fatal(http.ListenAndServe(addr, nil))
}

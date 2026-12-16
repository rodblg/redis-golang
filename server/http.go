package server

import (
	"fmt"
	"io"
	"log"

	"net/http"
)

func Health(port string) {

	healthHandler := func(w http.ResponseWriter, req *http.Request) {
		io.WriteString(w, "ok\n")
	}

	http.HandleFunc("/health", healthHandler)

	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%s", port), nil))
}

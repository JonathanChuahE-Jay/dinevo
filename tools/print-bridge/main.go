// Command print-bridge runs on a till (or any PC on the restaurant LAN). Browsers cannot open raw TCP
// connections, so this tiny program polls the Restaurant OS API for queued print jobs and sends the ESC/POS
// bytes to the network printer (port 9100), then reports success or failure.
//
//	PRINT_API=https://api.example.com PRINT_TOKEN=<staff access token> PRINT_BRANCH=<branch uuid> print-bridge
//
// It only ever connects to printer addresses configured in the restaurant's own printer list.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type job struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Payload []byte `json:"payload_base64"` // encoding/json decodes base64 strings into []byte
}

func main() {
	api := strings.TrimRight(os.Getenv("PRINT_API"), "/")
	token, branch := os.Getenv("PRINT_TOKEN"), os.Getenv("PRINT_BRANCH")
	if api == "" || token == "" || branch == "" {
		log.Fatal("set PRINT_API, PRINT_TOKEN and PRINT_BRANCH")
	}
	every := 2 * time.Second
	c := &http.Client{Timeout: 10 * time.Second}
	log.Printf("print bridge polling %s every %s", api, every)
	for {
		if err := poll(c, api, token, branch); err != nil {
			log.Printf("poll: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		time.Sleep(every)
	}
}

func poll(c *http.Client, api, token, branch string) error {
	req, _ := http.NewRequest("GET", api+"/v1/branches/"+branch+"/print-jobs/pending", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		return fmt.Errorf("api status %d: %.200s", res.StatusCode, b)
	}
	var jobs []job
	if err := json.Unmarshal(b, &jobs); err != nil {
		return err
	}
	for _, j := range jobs {
		err := send(j)
		ok := err == nil
		msg := ""
		if err != nil {
			msg = err.Error()
			log.Printf("job %s failed: %v", j.ID, err)
		} else {
			log.Printf("job %s printed (%s)", j.ID, j.Kind)
		}
		body, _ := json.Marshal(map[string]any{"ok": ok, "error": msg})
		rq, _ := http.NewRequest("POST", api+"/v1/print-jobs/"+j.ID+"/result", bytes.NewReader(body))
		rq.Header.Set("Authorization", "Bearer "+token)
		rq.Header.Set("Content-Type", "application/json")
		if rr, err := c.Do(rq); err == nil {
			rr.Body.Close()
		}
	}
	return nil
}

func send(j job) error {
	if j.Host == "" {
		return fmt.Errorf("printer has no host configured")
	}
	if len(j.Payload) == 0 {
		return fmt.Errorf("empty job")
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(j.Host, fmt.Sprint(j.Port)), 4*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(6 * time.Second))
	_, err = conn.Write(j.Payload)
	return err
}

var _ = base64.StdEncoding

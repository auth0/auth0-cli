package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
	"time"
)

func init() {
	modes["run-for"] = runFor
	modes["call-headers"] = callHeaders
	modes["env-files"] = envFiles
}

// runFor runs for the time in --duration= and ends with code 0. When --path= is
// set it then makes that call through the proxy and prints the answer in the form
// of the call-report mode, so that a run that has lasted shows that the proxy
// still answers.
func runFor(options map[string]string) int {
	duration, err := time.ParseDuration(options["--duration"])
	if err != nil {
		return 2
	}

	time.Sleep(duration)

	if options["--path"] == "" {
		return 0
	}

	return callReport(options)
}

// callHeaders makes a call through the proxy with the headers in --headers=, which
// is a list of name:value pairs separated by a vertical bar, and prints the answer
// in the form of the call-report mode.
func callHeaders(options map[string]string) int {
	headers := map[string]string{}

	for _, pair := range strings.Split(options["--headers"], "|") {
		if name, value, found := strings.Cut(pair, ":"); found {
			headers[name] = value
		}
	}

	response, body, code := getWith(options["--path"], headers)
	if response == nil {
		return code
	}

	data, err := json.Marshal(callDoc{Status: response.StatusCode, Header: response.Header, Body: string(body)})
	if err != nil {
		return 2
	}

	fmt.Fprintln(os.Stdout, string(data))

	return 0
}

// fileDoc is what the env-files mode prints for a variable that names a file.
type fileDoc struct {
	Path        string `json:"path"`
	Exists      bool   `json:"exists"`
	Certificate bool   `json:"certificate"`

	// Content is the text of the file, which holds certificates only.
	Content string `json:"content,omitempty"`
}

// envFiles prints, for each variable in --vars=, which is a list separated by
// commas, the path that it holds, whether the file exists while the plugin runs
// and whether it holds a PEM certificate that the plugin can load. It ends with
// code 0.
func envFiles(options map[string]string) int {
	docs := map[string]fileDoc{}

	for _, name := range strings.Split(options["--vars"], ",") {
		doc := fileDoc{Path: os.Getenv(name)}

		if data, err := os.ReadFile(doc.Path); err == nil {
			doc.Exists = true
			doc.Content = string(data)

			pool := x509.NewCertPool()
			doc.Certificate = pool.AppendCertsFromPEM(data)

			if block, _ := pem.Decode(data); block == nil {
				doc.Certificate = false
			}
		}

		docs[name] = doc
	}

	data, err := json.Marshal(docs)
	if err != nil {
		return 2
	}

	fmt.Fprintln(os.Stdout, string(data))

	return 0
}

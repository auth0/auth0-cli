// Command pluginfixture is the plugin that the tests of the plugin commands
// install and run. It is a small standalone program, so that the archives that the
// tests build, serve, download and hash stay small. It uses only the standard
// library and nothing from this module.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// modes are the modes of the fixture plugin that other files add. The mode comes
// from --mode= and the options from the other --name=value arguments. A mode
// returns the exit code of the plugin.
var modes = map[string]func(options map[string]string) int{
	"call-report": callReport,
}

// reportDoc is what the fixture plugin prints in its report mode.
type reportDoc struct {
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
}

// callDoc is what the fixture plugin prints in its call-report mode: the answer
// that it got from the proxy to its call.
type callDoc struct {
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   string      `json:"body"`
}

// main runs the fixture plugin. Its mode comes from --mode=, and the other options
// from --code=, --path=, --marker= and --signal=. Everything else is only
// reported, which is how a test sees the arguments that the CLI passed on.
func main() {
	os.Exit(run(os.Args))
}

func run(args []string) int {
	options := map[string]string{}

	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}

		if name, value, found := strings.Cut(arg, "="); found && strings.HasPrefix(name, "--") {
			options[name] = value
		}
	}

	if mode, found := modes[options["--mode"]]; found {
		return mode(options)
	}

	switch options["--mode"] {
	case "exit":
		code, _ := strconv.Atoi(options["--code"])

		return code
	case "sleep":
		_ = os.WriteFile(options["--marker"], []byte(strconv.Itoa(os.Getpid())), 0o600)

		time.Sleep(time.Minute)

		return 0
	case "sleep-ignore-term":
		signal.Ignore(syscall.SIGTERM)

		_ = os.WriteFile(options["--marker"], []byte(strconv.Itoa(os.Getpid())), 0o600)

		time.Sleep(time.Minute)

		return 0
	case "call":
		result := call(options["--path"])

		// A plugin that was denied a call can still end with an error of its own.
		if code, err := strconv.Atoi(options["--code"]); err == nil && result == 0 {
			return code
		}

		return result
	case "call-sleep":
		if code := call(options["--path"]); code != 0 {
			return code
		}

		_ = os.WriteFile(options["--marker"], []byte(strconv.Itoa(os.Getpid())), 0o600)

		time.Sleep(time.Minute)

		return 0
	default:
		return report(args[1:])
	}
}

// report prints the arguments and the environment of the plugin as JSON on
// stdout, and a line on stderr.
func report(args []string) int {
	env := map[string]string{}

	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}

	data, err := json.Marshal(reportDoc{Args: append([]string{}, args...), Env: env})
	if err != nil {
		return 2
	}

	fmt.Fprintln(os.Stdout, string(data))
	fmt.Fprintln(os.Stderr, "fixture stderr")

	return 0
}

// get makes a call to the Management API the way a plugin does, through the proxy
// with the secret of the run.
func get(path string) (*http.Response, []byte, int) {
	return getWith(path, nil)
}

// getWith is get with more headers on the request.
func getWith(path string, headers map[string]string) (*http.Response, []byte, int) {
	certificate, err := os.ReadFile(os.Getenv("AUTH0_PLUGIN_CA_CERT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return nil, nil, 2
	}

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certificate)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	request, err := http.NewRequest(http.MethodGet, "https://"+os.Getenv("AUTH0_PLUGIN_DOMAIN")+path, nil)
	if err != nil {
		return nil, nil, 2
	}

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	request.Header.Set("Authorization", "Bearer "+os.Getenv("AUTH0_PLUGIN_MANAGEMENT_TOKEN"))

	response, err := client.Do(request)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return nil, nil, 2
	}

	defer response.Body.Close()

	body, _ := io.ReadAll(response.Body)

	return response, body, 0
}

// call makes a call to the Management API through the proxy, and prints the status
// and the body.
func call(path string) int {
	response, body, code := get(path)
	if response == nil {
		return code
	}

	fmt.Fprintf(os.Stdout, "status=%d\n%s\n", response.StatusCode, body)

	return 0
}

// callReport makes a call to the Management API through the proxy, as a plugin
// does, and prints the status, the headers and the body of the answer as one line
// of JSON. It ends with the code of --code= when there is one, so that a plugin
// that was denied a call can fail with a code of its own.
func callReport(options map[string]string) int {
	response, body, code := get(options["--path"])
	if response == nil {
		return code
	}

	data, err := json.Marshal(callDoc{Status: response.StatusCode, Header: response.Header, Body: string(body)})
	if err != nil {
		return 2
	}

	fmt.Fprintln(os.Stdout, string(data))

	if code, err := strconv.Atoi(options["--code"]); err == nil {
		return code
	}

	return 0
}

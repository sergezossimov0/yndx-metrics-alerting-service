// Agent collects runtime and system metrics and reports them to the metrics
// server in batches.
//
// Usage:
//
//	agent [flags]
//
// The flags are:
//
//	-a ADDRESS          server address (default localhost:8080)
//	-p POLL_INTERVAL    seconds between metric polls (default 2)
//	-r REPORT_INTERVAL  seconds between reports to the server (default 10)
//	-k KEY              key to sign request bodies (HashSHA256 header)
//	-l RATE_LIMIT       maximum number of concurrent requests (default 1)
//
// Each flag can also be set with the environment variable named after it;
// the variable wins over the flag. What is collected and how it is sent is
// described in package internal/agent.
package main

// Package integration holds tests that build cmd/voiceserver and run the
// real binary as a separate process on the fake tools in testdata/bin.
// They are behind the "integration" build tag, so plain go test ./...
// stays fast:
//
//	go test -tags integration -count=1 ./internal/integration/
//
// TestGolden records the server's responses for one plain and two stream
// turns into tools/webtest/golden/, which tools/webtest/run.mjs feeds into
// web/app.js. Refresh them after a deliberate format change with:
//
//	go test -tags integration -count=1 ./internal/integration/ -run TestGolden -update
package integration

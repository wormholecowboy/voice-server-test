//go:build integration && race

package integration

// raceBuild is set when the tests run with -race; the server binary is
// then built with -race too, and a data race in it fails the test.
const raceBuild = true

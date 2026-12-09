package feature_test

import (
	"testing"
	"time"

	"app/tests"
)

func TestHealthzAnswersWithTheVersion(t *testing.T) {
	client := tests.New(t)
	client.Get("/healthz").AssertOK().AssertJSON(map[string]string{"status": "ok", "version": "dev"})
	client.Get("/up").AssertOK()
}

func TestWorkerHealthcheckFollowsTheHeartbeat(t *testing.T) {
	client := tests.New(t)
	client.Command("ronda:healthcheck").AssertFailed()
	client.Command("ronda:healthcheck --worker").AssertFailed().AssertErrorOutputContains("no heartbeat")

	if err := client.Tick("worker.heartbeat"); err != nil {
		t.Fatal(err)
	}
	client.Command("ronda:healthcheck --worker").AssertSuccessful()

	client.Travel(3 * time.Minute)
	client.Command("ronda:healthcheck --worker").AssertFailed().AssertErrorOutputContains("old")
}

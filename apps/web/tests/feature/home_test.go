package feature_test

import (
	"testing"

	"app/tests"
)

func TestTheHomePageRenders(t *testing.T) {
	client := tests.New(t)

	client.Get("/").AssertOK().AssertInertia("Home")
}

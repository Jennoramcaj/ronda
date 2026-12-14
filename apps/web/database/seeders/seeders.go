package seeders

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/db"

	"app/database/factories"
	"app/models"
)

var All = []laravel.Seeder{
	{Name: "database", Run: database},
	{Name: "test_jobs", Run: testJobs},
}

func database(ctx context.Context) error {
	// _, err := factories.User.CreateMany(ctx, 10)

	_, err := factories.User.Create(ctx, func(user *models.User) {
		user.Name = "Test User"
		user.Email = "test@example.com"
	})

	return err
}

// testJobs unschedules the TimescaleDB jobs of a test database copy
// (<database>_test_N), and does nothing anywhere else. tests.New seeds it into
// every rebuilt copy: a refresh job running in an idle copy would race the
// DROP of its next rebuild ("tuple concurrently deleted"), and tests read the
// aggregates in real time anyway.
func testJobs(ctx context.Context) error {
	_, err := db.Exec(ctx, `
		select alter_job(j.job_id, scheduled => false) from timescaledb_information.jobs j
		where j.job_id >= 1000 and current_database() ~ '_test_[0-9]+$'`)
	return err
}

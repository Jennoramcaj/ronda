<?php

use App\Models\Post;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Schedule;

Artisan::command('sandbox:heartbeat', function () {
    $this->info('posts: '.Post::count());
})->purpose('Scheduled task monitored by Sentry crons');

Schedule::command('sandbox:heartbeat')->everyMinute()->sentryMonitor('sandbox-heartbeat');

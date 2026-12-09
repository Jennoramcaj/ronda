<?php

use App\Models\Author;
use App\Models\Post;
use Sentry\SentrySdk;
use Sentry\Tracing\TransactionContext;
use Sentry\Tracing\TransactionSource;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Schedule;

Artisan::command('sandbox:heartbeat', function () {
    $this->info('posts: '.Post::count());
})->purpose('Scheduled task monitored by Sentry crons');

Schedule::command('sandbox:heartbeat')->everyMinute()->sentryMonitor('sandbox-heartbeat');

// sentry-laravel traces scheduled commands only: a command run by hand gets its transaction here,
// as an app that wants its commands traced would do.
Artisan::command('sandbox:digest', function () {
    $transaction = \Sentry\startTransaction(
        TransactionContext::make()->setName('sandbox:digest')->setOp('console.command')->setSource(TransactionSource::task())
    );
    SentrySdk::getCurrentHub()->setSpan($transaction);

    $this->info('authors: '.Author::count().', posts: '.Post::count());
    Post::latest()->limit(3)->pluck('title');

    $transaction->finish();
})->purpose('Traced console command for the console-command scenario');

<?php

use App\Jobs\FlakyDigest;
use App\Jobs\PublishDigest;
use App\Jobs\ReleasedDigest;
use App\Jobs\SlowDigest;
use App\Models\Author;
use App\Models\Post;
use App\Sentry\BeforeSend;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Route;
use Sentry\Severity;
use Sentry\State\Scope;

use function Sentry\captureException;
use function Sentry\captureMessage;
use function Sentry\configureScope;
use function Sentry\withScope;

Route::get('/', fn () => 'Ronda sandbox: see /scenarios/{name}');

Route::prefix('scenarios')->group(function () {
    Route::get('unhandled-exception', function () {
        throw new RuntimeException('Sandbox unhandled exception');
    });

    Route::get('capture-exception', function () {
        try {
            throw new LogicException('Sandbox captured exception');
        } catch (LogicException $e) {
            captureException($e);
        }

        return 'captured';
    });

    Route::get('capture-message', function () {
        captureMessage('Sandbox message', Severity::warning());

        return 'captured';
    });

    Route::get('user-context', function () {
        configureScope(fn (Scope $scope) => $scope->setUser([
            'id' => '42',
            'username' => 'sandbox-user',
            'email' => 'sandbox-user@example.com',
        ]));

        captureException(new DomainException('Sandbox exception with user'));

        return 'captured';
    });

    Route::get('custom-fingerprint', function () {
        withScope(function (Scope $scope) {
            $scope->setFingerprint(['sandbox', 'custom-fingerprint']);
            captureException(new UnexpectedValueException('Sandbox exception with custom fingerprint'));
        });

        return 'captured';
    });

    Route::get('queries', function () {
        return [
            'authors' => Author::count(),
            'latest' => Post::latest()->limit(5)->pluck('title'),
            'first' => Author::with('posts')->first()?->name,
        ];
    });

    Route::get('n-plus-one', function () {
        return Author::all()->map(fn (Author $author) => [
            'author' => $author->name,
            'posts' => $author->posts->count(),
        ]);
    });

    Route::get('http-client', function () {
        return Http::timeout(5)->get(url('/scenarios/http-target'))->json();
    });

    // Called by the Vue sandbox (capture-vue.mjs, "distributed"): its sentry-trace and baggage headers
    // continue the browser's trace here (CORS in config/cors.php).
    Route::get('distributed', function () {
        return [
            'authors' => Author::count(),
            'latest' => Post::latest()->limit(3)->pluck('title'),
        ];
    });

    Route::get('http-target', fn () => ['ok' => true]);
    Route::get('http-target/{id}', fn (string $id) => ['id' => $id]);

    // The same queries on the Postgres connection: its SQL differs from MySQL's (quoting, placeholders).
    Route::get('queries-pgsql', function () {
        return [
            'authors' => Author::on('pgsql')->count(),
            'latest' => Post::on('pgsql')->latest()->limit(5)->pluck('title'),
            'first' => Author::on('pgsql')->with('posts')->first()?->name,
            'search' => DB::connection('pgsql')->select('select id from posts where title ilike ? and id > ? order by id limit 3', ['%a%', 1]),
        ];
    });

    // Slow on purpose: SLEEP keeps the query running for 300 ms.
    Route::get('slow-query', function () {
        return DB::select('select sleep(0.3) as slept, count(*) as posts from posts where title like ?', ['%a%']);
    });

    // Outgoing requests with ids and query strings in the URL, which normalization must remove.
    Route::get('http-client-ids', function () {
        return [
            Http::timeout(5)->get(url('/scenarios/http-target/12345'), ['page' => 2])->json(),
            Http::timeout(5)->get(url('/scenarios/http-target/9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b'), ['ref' => 'mail'])->json(),
            Http::timeout(5)->get(url('/scenarios/http-target/a3f9b2c4d5e6f708'), ['v' => 1])->json(),
        ];
    });

    // Cache keys with ids: numeric, uuid and a date.
    Route::get('cache-keys', function () {
        Cache::put('user:42:profile', ['name' => 'Sandbox'], 60);
        $profile = Cache::get('user:42:profile');
        $views = Cache::get('post:9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b:views');
        $totals = Cache::remember('report:2026-12-09:totals', 60, fn () => Post::count());

        return compact('profile', 'views', 'totals');
    });

    Route::get('queue-job-failed', function () {
        FlakyDigest::dispatch();

        return 'dispatched';
    });

    Route::get('cache', function () {
        Cache::forget('sandbox:authors');
        $miss = Cache::get('sandbox:authors');
        Cache::put('sandbox:authors', Author::count(), 60);
        $hit = Cache::get('sandbox:authors');

        return ['miss' => $miss, 'hit' => $hit];
    });

    Route::get('queue-job', function () {
        PublishDigest::dispatch();

        return 'dispatched';
    });

    Route::get('queue-job-released', function () {
        ReleasedDigest::dispatch();

        return 'dispatched';
    });

    Route::get('queue-job-timeout', function () {
        SlowDigest::dispatch();

        return 'dispatched';
    });

    // Monolog keeps {placeholders} in the message and sends the context as attributes; only
    // \Sentry\logger() with sprintf values sends sentry.message.template and its parameters.
    Route::get('log-structured', function () {
        Log::info('Order {order} shipped to {city}', [
            'order' => 1042,
            'city' => 'Torino',
            'customer' => ['plan' => 'pro', 'authors' => Author::count()],
            'password' => 'not-a-real-password',
        ]);
        Log::error('Payment declined for order {order}', ['order' => 1043, 'retryable' => false]);
        \Sentry\logger()->info('Digest sent to %d authors in %s', [12, 'sandbox'], ['digest.kind' => 'weekly', 'digest.ratio' => 0.75]);

        return 'logged';
    });

    Route::get('log', function () {
        Log::info('Sandbox log', ['scenario' => 'log', 'authors' => Author::count()]);
        Log::warning('Sandbox warning log');

        return 'logged';
    });

    // Unhandled, then dropped by App\Sentry\BeforeSend: sentry-php sends a client report instead.
    Route::get('before-send-discard', fn () => throw new RuntimeException(BeforeSend::DISCARD));

    // POST only: the method-not-allowed scenario sends a GET, which matches no route (405).
    Route::post('post-only', fn () => 'posted');
});

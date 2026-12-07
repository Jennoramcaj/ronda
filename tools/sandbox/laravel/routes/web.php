<?php

use App\Jobs\PublishDigest;
use App\Models\Author;
use App\Models\Post;
use App\Sentry\BeforeSend;
use Illuminate\Support\Facades\Cache;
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

    Route::get('http-target', fn () => ['ok' => true]);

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

    Route::get('log', function () {
        Log::info('Sandbox log', ['scenario' => 'log', 'authors' => Author::count()]);
        Log::warning('Sandbox warning log');

        return 'logged';
    });

    // Unhandled, then dropped by App\Sentry\BeforeSend: sentry-php sends a client report instead.
    Route::get('before-send-discard', fn () => throw new RuntimeException(BeforeSend::DISCARD));
});

<?php

namespace App\Jobs;

use App\Models\Post;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use RuntimeException;

// Fails on every attempt: the worker retries it once, then marks it failed.
class FlakyDigest implements ShouldQueue
{
    use Queueable;

    public int $tries = 2;

    public int $backoff = 0;

    public function handle(): void
    {
        Post::count();

        throw new RuntimeException('Sandbox job failure');
    }
}

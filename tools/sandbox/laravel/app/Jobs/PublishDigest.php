<?php

namespace App\Jobs;

use App\Models\Post;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Cache;

class PublishDigest implements ShouldQueue
{
    use Queueable;

    public function handle(): void
    {
        Cache::put('digest:latest', Post::latest()->limit(5)->pluck('title')->all(), 60);
    }
}

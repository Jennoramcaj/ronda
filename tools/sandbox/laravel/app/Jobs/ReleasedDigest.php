<?php

namespace App\Jobs;

use App\Models\Post;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

// Released back to the queue on its first attempt, done on the second.
class ReleasedDigest implements ShouldQueue
{
    use Queueable;

    public int $tries = 2;

    public function handle(): void
    {
        if ($this->attempts() === 1) {
            $this->release(0);

            return;
        }

        Post::count();
    }
}

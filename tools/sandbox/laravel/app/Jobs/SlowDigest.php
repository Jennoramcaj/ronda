<?php

namespace App\Jobs;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

// Runs past its timeout: the worker kills itself (pcntl) and, with one try, marks the job failed.
class SlowDigest implements ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = 1;

    public function handle(): void
    {
        sleep(4);
    }
}

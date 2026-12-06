<?php

namespace App\Providers;

use Illuminate\Support\ServiceProvider;
use Sentry\ClientReport\ClientReportAggregator;

class AppServiceProvider extends ServiceProvider
{
    public function boot(): void
    {
        // sentry-php 4.x records client reports but never sends them on its own
        // (automatic flushing arrives in 5.0). A shutdown function runs after
        // the SDK has finished the transaction, so its discard is included.
        register_shutdown_function(fn () => ClientReportAggregator::getInstance()->flush());
    }
}

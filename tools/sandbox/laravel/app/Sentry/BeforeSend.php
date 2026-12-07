<?php

namespace App\Sentry;

use Sentry\Event;
use Sentry\EventHint;

/**
 * before_send as a [class, method] callable: unlike a closure it survives config:cache.
 */
final class BeforeSend
{
    public const DISCARD = 'ronda-sandbox: discarded by before_send';

    // Drops the before-send-discard scenario's exception, so sentry-php records a client report.
    public static function handle(Event $event, ?EventHint $hint): ?Event
    {
        return $hint?->exception?->getMessage() === self::DISCARD ? null : $event;
    }
}

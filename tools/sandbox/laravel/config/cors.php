<?php

// Sandbox only: the Vue sandbox calls /scenarios/distributed with Sentry's trace headers.
return [
    'paths' => ['scenarios/distributed'],
    'allowed_methods' => ['GET'],
    'allowed_origins' => ['http://127.0.0.1:4173'],
    'allowed_origins_patterns' => [],
    'allowed_headers' => ['sentry-trace', 'baggage'],
    'exposed_headers' => [],
    'max_age' => 0,
    'supports_credentials' => false,
];

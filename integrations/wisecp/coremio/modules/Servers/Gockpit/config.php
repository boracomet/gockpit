<?php

return [
    'name' => 'Gockpit',
    'type' => 'hosting',
    'use-access-hash' => true, // the app password: the field for passwords is too short for it
    'require-access-hash' => true,
    'use-test-connection' => true,
    'use-port' => true,
    'secure-port' => 8443,
    'not-secure-port' => 8443,
    'use-ssl' => true,
    'fields' => ['fingerprint' => ['type' => 'text', 'name' => '{lang.fingerprint}']],
    'service-relationship' => 'domain',
    'supported' => ['disk-bandwidth-usage', 'change-password'],
    'metrics' => ['disk', 'bandwidth'],
];

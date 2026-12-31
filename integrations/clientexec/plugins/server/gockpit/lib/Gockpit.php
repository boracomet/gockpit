<?php
/**
 * Gockpit for PHP: sells hosting from a program of your own. One file, PHP 7.4 or newer with cURL.
 *
 *     $shop = new GockpitShop('panel.example.com', 8443, 'gp_…');
 *     $made = $shop->make(['order' => 'A-1001', 'email' => 'ada@example.com', 'package' => 'Starter', 'domain' => 'example.com']);
 *     mail($made['email'], $made['letter']['subject'], $made['letter']['text']);
 *     header('Location: ' . $shop->link('A-1001'));   // one click, without a password
 */

if (!class_exists('GockpitError', false)) {
    /** Something the panel said no to. field names the value that is not right, status is the one of HTTP or 0. */
    class GockpitError extends RuntimeException
    {
        public $field = '';
        public $status = 0;
    }

    class GockpitShop
    {
        /** @var callable|null called with name, fields, answer and the texts to hide from a log */
        public $log;
        private $base;
        private $password;
        private $pin;

        /** $pin is the fingerprint of the panel's key, sha256//…, only for a panel whose certificate nobody signed. */
        public function __construct($host, $port, $password, $pin = '')
        {
            $host = trim((string) $host);
            $host = preg_replace('~^https://|/.*$~', '', $host);
            if ($host === '' || !preg_match('~^(\[[0-9A-Fa-f:]+\]|[A-Za-z0-9.-]+)$~', $host)) {
                throw new GockpitError('The address of the panel is missing or not right.');
            }
            $this->base = 'https://' . $host . ':' . ((int) $port ?: 8443);
            $this->password = trim((string) $password);
            $this->pin = trim((string) $pin);
            if ($this->pin !== '' && !preg_match('~^sha256//[A-Za-z0-9+/]{43}=$~', $this->pin)) {
                throw new GockpitError('The fingerprint of the panel has to look like sha256//…, or stay empty.');
            }
        }

        /** The address of the panel, for a plain link. */
        public function address()
        {
            return $this->base;
        }

        /** Packages, programs, servers and languages an order can choose from. Good for testing the connection, too. */
        public function choices()
        {
            return $this->call('order_choices');
        }

        /** Names of the packages for a list, optionally only those for customers or resellers. */
        public function packages($role = '')
        {
            $out = [];
            foreach ($this->choices()['packages'] as $p) {
                if ($role === '' || $p['role'] === $role) {
                    $out[$p['name']] = $p['name'];
                }
            }
            return $out;
        }

        /** Sets up an order. The same number again answers with the same account and makes nothing twice. */
        public function make(array $order)
        {
            return $this->call('make_order', self::filled($order))['data'];
        }

        /** How an order stands, and everything its customer has to know. */
        public function show($order)
        {
            return $this->call('show_order', ['order' => (string) $order]);
        }

        /** All orders, by their number, with disk space and traffic in MB. */
        public function all()
        {
            return array_column($this->call('list_orders'), null, 'order');
        }

        /** Waits until the website of an order is ready. For scripts, not for a page somebody waits for. */
        public function wait($order, $seconds = 300)
        {
            for ($end = time() + $seconds; ; sleep(3)) {
                $o = $this->show($order);
                if ($o['state'] !== 'working' || time() >= $end) {
                    return $o;
                }
            }
        }

        /** Changes package, password, email or name. */
        public function change($order, array $fields)
        {
            $this->call('change_order', self::filled($fields) + ['order' => (string) $order]);
        }

        /** Extras on top of the package, such as ['disk' => 5120, 'domains' => 2]. 0 takes one back. */
        public function more($order, array $extras)
        {
            $this->call('give_order_more', $extras + ['order' => (string) $order]);
        }

        public function pause($order)
        {
            $this->call('pause_order', ['order' => (string) $order, 'on' => true]);
        }

        public function resume($order)
        {
            $this->call('pause_order', ['order' => (string) $order, 'on' => false]);
        }

        /** Deletes the account of an order. Its backups stay in the panel. */
        public function remove($order)
        {
            $this->call('remove_order', ['order' => (string) $order, 'confirm' => (string) $order]);
        }

        /**
         * An address that signs in once, within two minutes. Make it when somebody clicks and lead them there at once.
         * $open: panel, sites, files, databases, mail, dns, backups, apps, usage, or app for the installed program.
         */
        public function link($order, $open = 'panel')
        {
            $to = $this->call('order_link', ['order' => (string) $order, 'open' => $open])['data']['link'];
            if (strncmp($to, 'https://', 8) !== 0) {
                throw new GockpitError('The panel answered with a link that is not safe.');
            }
            return $to;
        }

        /**
         * Tells whether a message really comes from the panel. $header is X-Gockpit-Signature, $body the raw input and
         * $secret what "Notifications" showed when the address was added.
         */
        public static function genuine($header, $body, $secret, $age = 300)
        {
            if (!preg_match('~^t=([0-9]{1,12}),v1=([0-9a-f]{64})$~', (string) $header, $m) || abs(time() - (int) $m[1]) > $age) {
                return false;
            }
            return hash_equals(hash_hmac('sha256', $m[1] . '.' . $body, $secret), $m[2]);
        }

        /** Any tool of the panel by its name. GET /api on the panel lists them. */
        public function call($name, array $fields = [])
        {
            $c = curl_init($this->base . '/api/' . rawurlencode($name));
            curl_setopt_array($c, [
                CURLOPT_POST => true,
                CURLOPT_POSTFIELDS => json_encode((object) $fields, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE),
                CURLOPT_HTTPHEADER => ['Content-Type: application/json', 'Accept: application/json', 'Authorization: Bearer ' . $this->password],
                CURLOPT_RETURNTRANSFER => true,
                CURLOPT_CONNECTTIMEOUT => 10,
                CURLOPT_TIMEOUT => 90,
                CURLOPT_PROTOCOLS => CURLPROTO_HTTPS,
                CURLOPT_SSL_VERIFYPEER => true,
                CURLOPT_SSL_VERIFYHOST => 2,
            ]);
            if ($this->pin !== '') {
                // The key itself is checked, so it does not matter who signed the certificate or which name stands in it.
                curl_setopt_array($c, [CURLOPT_PINNEDPUBLICKEY => $this->pin, CURLOPT_SSL_VERIFYPEER => false, CURLOPT_SSL_VERIFYHOST => 0]);
            }
            $raw = curl_exec($c);
            $error = curl_error($c);
            $status = (int) curl_getinfo($c, CURLINFO_RESPONSE_CODE);
            unset($c);
            $out = is_string($raw) ? json_decode($raw, true) : null;
            if ($this->log) {
                $in = isset($out['data']) && is_array($out['data']) ? $out['data'] : (is_array($out) ? $out : []);
                $hide = [$this->password, $fields['password'] ?? '', $in['link'] ?? '', $in['password'] ?? '', $in['app_password'] ?? ''];
                call_user_func($this->log, $name, $fields, is_string($raw) ? $raw : $error, array_values(array_filter($hide, 'strlen')));
            }
            if ($raw === false) {
                throw new GockpitError('The panel does not answer: ' . $error);
            }
            if ($status !== 200 || !is_array($out)) {
                $e = new GockpitError((string) ($out['error']['text'] ?? 'The panel answered with status ' . $status . '.'));
                $e->field = (string) ($out['error']['field'] ?? '');
                $e->status = $status;
                throw $e;
            }
            if (isset($out['work']['error'])) { // work that went wrong in the background
                throw new GockpitError((string) $out['work']['error']);
            }
            return $out;
        }

        private static function filled(array $a)
        {
            return array_filter($a, function ($v) {
                return $v !== null && $v !== '' && $v !== false;
            });
        }
    }
}

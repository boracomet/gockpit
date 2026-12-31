<?php

require_once __DIR__ . '/lib/Gockpit.php';

/**
 * Gockpit for HostBill: makes, pauses, changes and deletes accounts when an order says so. How to set it up stands in
 * README.md. Nothing leaves these methods as an exception: HostBill reads true, false and addError.
 */
class gockpit extends HostingModule
{
    protected $modname = 'Gockpit';
    protected $description = 'Web hosting accounts on a Gockpit panel';
    protected $version = '1.0';

    protected $serverFields = ['hostname' => true, 'ip' => true, 'password' => true, 'field1' => true, 'field2' => true, 'ssl' => false, 'username' => false, 'hash' => false, 'maxaccounts' => false, 'status_url' => false, 'nameservers' => true];
    protected $serverFieldsDescription = ['password' => 'App password, from the page Orders of the panel', 'field1' => 'Port, usually 8443', 'field2' => 'Fingerprint of the key, sha256//…, only when the panel has no certificate of its own'];

    protected $options = [
        'option1' => ['name' => 'Package', 'value' => false, 'type' => 'loadable', 'default' => 'getPackages'],
        'option2' => ['name' => 'Program', 'value' => false, 'type' => 'loadable', 'default' => 'getPrograms'],
        'option3' => ['name' => 'Make the website', 'value' => '1', 'type' => 'check', 'default' => '1'],
        'option4' => ['name' => 'Language', 'value' => 'en', 'type' => 'select', 'default' => ['en', 'tr']],
    ];

    protected $details = [
        'option1' => ['name' => 'username', 'value' => false, 'type' => 'input', 'default' => false],
        'option2' => ['name' => 'password', 'value' => false, 'type' => 'input', 'default' => false],
        'option3' => ['name' => 'domain', 'value' => false, 'type' => 'input', 'default' => false],
        'option4' => ['name' => 'order', 'value' => false, 'type' => 'hidden', 'default' => false],
    ];

    private $server = [];

    public function connect($connect)
    {
        $this->server = $connect;
    }

    public function testConnection()
    {
        return $this->ask(function ($shop) {
            $shop->choices();
        });
    }

    public function getPackages()
    {
        return $this->names('packages', 'name', 'name');
    }

    public function getPrograms()
    {
        $all = $this->names('apps', 'name', 'title');
        return $all === false ? false : array_merge([['', '-']], $all);
    }

    public function Create()
    {
        return $this->ask(function ($shop) {
            $client = $this->client_data ?? [];
            $app = $this->option('option2');
            $made = $shop->make([
                'order' => $this->order(),
                'shop' => 'HostBill',
                'email' => $client['email'] ?? '',
                'name' => trim(($client['firstname'] ?? '') . ' ' . ($client['lastname'] ?? '')),
                'short' => $this->detail('option1'),
                'password' => $this->detail('option2'),
                'package' => $this->option('option1'),
                'domain' => $app !== '' || $this->option('option3') === '1' ? $this->detail('option3') : '',
                'app' => $app,
                'locale' => $this->option('option4') === 'tr' ? 'tr' : 'en',
            ]);
            $this->details['option1']['value'] = $made['login']; // HostBill keeps them, its letters say them
            if (!empty($made['password'])) {
                $this->details['option2']['value'] = $made['password'];
            }
            $this->details['option4']['value'] = $made['order'];
        });
    }

    public function Suspend()
    {
        return $this->ask(function ($shop) {
            $shop->pause($this->order());
        });
    }

    public function Unsuspend()
    {
        return $this->ask(function ($shop) {
            $shop->resume($this->order());
        });
    }

    public function Terminate()
    {
        return $this->ask(function ($shop) {
            $shop->remove($this->order());
        });
    }

    public function ChangePassword($newpassword)
    {
        return $this->ask(function ($shop) use ($newpassword) {
            $shop->change($this->order(), ['password' => $newpassword]);
            $this->details['option2']['value'] = $newpassword;
        });
    }

    public function ChangePackage()
    {
        return $this->ask(function ($shop) {
            $shop->change($this->order(), ['package' => $this->option('option1')]);
        });
    }

    public function getSynchInfo()
    {
        $out = false;
        $this->ask(function ($shop) use (&$out) {
            $out = ['suspended' => $shop->show($this->order())['state'] === 'paused'];
        });
        return $out;
    }

    public function getPanelLoginUrl()
    {
        try {
            return $this->shop()->address() . '/login';
        } catch (GockpitError $e) {
            return '';
        }
    }

    /** A link that signs in once, for the widget of the client and the page of the staff. False when it did not work. */
    public function signIn($open = 'panel')
    {
        $to = false;
        $this->ask(function ($shop) use (&$to, $open) {
            $to = $shop->link($this->order(), $open === 'app' ? 'app' : 'panel');
        });
        return $to;
    }

    /** How the account stands, without its passwords. */
    public function look()
    {
        $o = false;
        $this->ask(function ($shop) use (&$o) {
            $o = array_diff_key($shop->show($this->order()), ['password' => 1, 'app_password' => 1, 'letter' => 1]);
        });
        return $o;
    }

    private function order()
    {
        $kept = $this->detail('option4');
        if ($kept !== '') {
            return $kept;
        }
        $id = (int) ($this->account_details['id'] ?? 0);
        if ($id < 1) {
            throw new GockpitError('HostBill did not say which account this is.');
        }
        return 'hostbill-' . $id;
    }

    private function option($name)
    {
        $v = $this->options[$name]['value'] ?? '';
        return trim((string) (is_array($v) ? reset($v) : $v));
    }

    private function detail($name)
    {
        return trim((string) ($this->details[$name]['value'] ?? ''));
    }

    private function names($list, $id, $label)
    {
        $out = false;
        $this->ask(function ($shop) use (&$out, $list, $id, $label) {
            $out = array_map(function ($x) use ($id, $label) {
                return [$x[$id], $x[$label]];
            }, $shop->choices()[$list]);
        });
        return $out;
    }

    private function shop()
    {
        $s = $this->server;
        return new GockpitShop(($s['host'] ?? '') ?: (($s['hostname'] ?? '') ?: ($s['ip'] ?? '')), $s['field1'] ?? 0, $s['password'] ?? '', $s['field2'] ?? '');
    }

    private function ask(callable $f)
    {
        try {
            $f($this->shop());
            return true;
        } catch (Throwable $e) {
            $this->addError($e->getMessage());
            return false;
        }
    }
}

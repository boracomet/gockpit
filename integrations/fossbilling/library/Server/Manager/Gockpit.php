<?php

declare(strict_types=1);

/**
 * Gockpit for FOSSBilling: makes, pauses, changes and deletes accounts when an order says so. How to set it up stands
 * in README.md. FOSSBilling gives no number of the order, so the user name of the service takes its place.
 */
require_once __DIR__ . '/Gockpit/Client.php';

class Server_Manager_Gockpit extends Server_Manager
{
    public static function getForm(): array
    {
        return ['label' => 'Gockpit', 'form' => ['credentials' => ['fields' => [
            ['name' => 'password', 'type' => 'password', 'label' => 'App password', 'placeholder' => 'gp_…', 'required' => true, 'secret' => true],
            ['name' => 'username', 'type' => 'text', 'label' => 'Fingerprint of the key', 'placeholder' => 'sha256//…, only when the panel has no certificate of its own', 'required' => false],
        ]]]];
    }

    public function init()
    {
        if (empty($this->_config['host']) && empty($this->_config['ip'])) {
            throw new Server_Exception('The address of the panel is missing.');
        }
    }

    public function getLoginUrl(?Server_Account $account)
    {
        if ($account === null) { // a list of servers: no question to the panel
            return $this->shop()->address() . '/login';
        }
        return $this->ask(fn ($shop) => $shop->link($this->order($account)));
    }

    public function getResellerLoginUrl(?Server_Account $account)
    {
        return $this->getLoginUrl($account);
    }

    public function testConnection()
    {
        $this->ask(fn ($shop) => $shop->choices());

        return true;
    }

    public function createAccount(Server_Account $account)
    {
        $client = $account->getClient();
        $package = $account->getPackage();
        $app = (string) $package->getCustomValue('app');
        $order = [
            'order' => $this->order($account),
            'shop' => 'FOSSBilling',
            'email' => $client->getEmail(),
            'name' => trim((string) $client->getFullName()),
            'short' => $account->getUsername(),
            'password' => $account->getPassword(),
            'package' => $package->getName(),
            'domain' => $app !== '' || in_array($package->getCustomValue('website'), ['1', 'yes', 'on'], true) ? $account->getDomain() : '',
            'app' => $app,
            'locale' => $package->getCustomValue('locale') === 'tr' ? 'tr' : 'en',
        ];
        $this->ask(function ($shop) use ($order) {
            $new = $this->isNew($shop, $order['order']);
            try {
                $shop->make($order);
            } catch (GockpitError $e) {
                if ($new) { // FOSSBilling takes another user name next time, so nothing may stay behind this one
                    try {
                        $shop->remove($order['order']);
                    } catch (GockpitError) {
                        // there was nothing yet
                    }
                }
                throw $e;
            }
        });

        return true;
    }

    public function synchronizeAccount(Server_Account $account)
    {
        $this->ask(fn ($shop) => $shop->show($this->order($account)));

        return clone $account;
    }

    public function suspendAccount(Server_Account $account)
    {
        $this->ask(fn ($shop) => $shop->pause($this->order($account)));

        return true;
    }

    public function unsuspendAccount(Server_Account $account)
    {
        $this->ask(fn ($shop) => $shop->resume($this->order($account)));

        return true;
    }

    public function cancelAccount(Server_Account $account)
    {
        $this->ask(fn ($shop) => $shop->remove($this->order($account)));

        return true;
    }

    public function changeAccountPassword(Server_Account $account, string $newPassword)
    {
        $this->ask(fn ($shop) => $shop->change($this->order($account), ['password' => $newPassword]));

        return true;
    }

    public function changeAccountPackage(Server_Account $account, Server_Package $package)
    {
        $this->ask(fn ($shop) => $shop->change($this->order($account), ['package' => $package->getName()]));

        return true;
    }

    public function changeAccountUsername(Server_Account $account, string $newUsername)
    {
        throw new Server_Exception('The user name of an account stays as it is.');
    }

    public function changeAccountDomain(Server_Account $account, string $newDomain)
    {
        throw new Server_Exception('Change the domain in the panel, at the website itself.');
    }

    public function changeAccountIp(Server_Account $account, string $newIp)
    {
        throw new Server_Exception('An account has no address of its own.');
    }

    /** The user name is also what the panel knows the service by, so it has to be one that nobody had before. */
    public function generateUsername(string $domain): string
    {
        $name = substr(preg_replace('/[^a-z0-9]/', '', strtolower($domain)), 0, 7);
        if ($name === '' || !ctype_alpha($name[0])) {
            $name = 'w' . substr($name, 0, 6);
        }

        return $name . random_int(1000, 9999);
    }

    private function order(Server_Account $account): string
    {
        return 'fossbilling-' . $account->getUsername() . '-0';
    }

    private function isNew(GockpitShop $shop, string $order): bool
    {
        try {
            return $shop->show($order)['state'] === 'gone';
        } catch (GockpitError $e) {
            if ($e->status !== 404) {
                throw $e;
            }

            return true;
        }
    }

    private function shop(): GockpitShop
    {
        $c = $this->_config;

        return new GockpitShop($c['host'] ?: $c['ip'], $c['port'] ?? 0, $c['password'] ?? '', $c['username'] ?? '');
    }

    private function ask(callable $f)
    {
        try {
            return $f($this->shop());
        } catch (GockpitError $e) {
            throw new Server_Exception(':text:', [':text:' => $e->getMessage()]);
        }
    }
}

<?php

namespace WISECP\Modules\Servers;

use Exception;
use GockpitError;
use GockpitShop;
use ServerModule;

require_once __DIR__ . '/lib/Gockpit.php';

/**
 * Gockpit for WISECP 5: makes, pauses, changes and deletes accounts when an order says so. How to set it up stands in
 * README.md.
 */
class Gockpit extends ServerModule
{
    protected function define_server_info(array $server = []): void
    {
        $this->server = $server;
    }

    public function configure_features(): void
    {
    }

    public function test_connect(): array|bool
    {
        $this->ask(fn (GockpitShop $shop) => $shop->choices());

        return true;
    }

    public function product_configuration(array $data = []): array
    {
        try { // it can run before a server is chosen, then the names are typed
            $choices = $this->shop()->choices();
        } catch (\Throwable) {
            $choices = null;
        }
        $list = fn (?array $options, string $key): array => ['name' => $this->lang[$key], 'type' => $options === null ? 'text' : 'dropdown', 'value' => $data[$key] ?? ''] + ($options === null ? [] : ['options' => $options]);

        return [
            'package' => $list($choices ? array_column($choices['packages'], 'name', 'name') : null, 'package'),
            'app' => $list($choices ? ['' => '-'] + array_column($choices['apps'], 'title', 'name') : null, 'app'),
            'website' => ['name' => $this->lang['website'], 'type' => 'switch', 'checked' => (int) ($data['website'] ?? 1) === 1],
            'locale' => ['name' => $this->lang['locale'], 'type' => 'dropdown', 'value' => $data['locale'] ?? 'tr', 'options' => ['tr' => 'Türkçe', 'en' => 'English']],
        ];
    }

    public function save_product_configuration(array &$values): void
    {
        if (trim((string) ($values['package'] ?? '')) === '') {
            throw new Exception($this->lang['need_package']);
        }
        $values['website'] = (int) ($values['website'] ?? 0);
    }

    public function service_configuration(): array
    {
        return [];
    }

    public function save_service_configuration(array &$values): void
    {
    }

    public function create(): array|bool
    {
        $wish = $this->options['creation_info'] ?? [];
        $domain = (string) ($this->options['domain'] ?? '');
        $app = (string) ($wish['app'] ?? '');
        $user = $this->user ?? [];
        $made = $this->ask(fn (GockpitShop $shop) => $shop->make([
            'order' => $this->number(),
            'shop' => 'WISECP',
            'email' => $user['email'] ?? '',
            'name' => trim((string) ($user['full_name'] ?? '') ?: ($user['name'] ?? '') . ' ' . ($user['surname'] ?? '')),
            'package' => $wish['package'] ?? '',
            'domain' => $app !== '' || (int) ($wish['website'] ?? 0) === 1 ? $domain : '',
            'app' => $app,
            'locale' => ($wish['locale'] ?? '') === 'en' ? 'en' : 'tr',
        ]));

        return [
            'config' => ['user' => $made['short'], 'password' => $this->encode_str($made['password'] ?? '')],
            'login' => ['username' => $made['login'], 'password' => $this->encode_str($made['password'] ?? '')],
        ];
    }

    public function suspend(): bool
    {
        $this->ask(fn (GockpitShop $shop) => $shop->pause($this->number()));

        return true;
    }

    public function unsuspend(): bool
    {
        $this->ask(fn (GockpitShop $shop) => $shop->resume($this->number()));

        return true;
    }

    public function cancel(): bool
    {
        $this->ask(fn (GockpitShop $shop) => $shop->remove($this->number()));

        return true;
    }

    public function renew(): bool
    {
        return true;
    }

    public function upgrade(array $new_product = []): bool
    {
        $package = $this->options['creation_info']['package'] ?? '';
        foreach ([$new_product['module_data'] ?? null, $new_product['options']['module_data'] ?? null, $new_product['creation_info'] ?? null] as $x) {
            if (is_array($x) && !empty($x['package'])) {
                $package = $x['package'];
                break;
            }
        }
        $this->ask(fn (GockpitShop $shop) => $shop->change($this->number(), ['package' => $package]));

        return true;
    }

    public function change_password(string $password): bool
    {
        $this->ask(fn (GockpitShop $shop) => $shop->change($this->number(), ['password' => $password]));

        return true;
    }

    /** One click for the client. */
    public function sso_panel_login(): string
    {
        if (method_exists($this, 'client_sso_allowed') && !$this->client_sso_allowed()) {
            throw new Exception($this->lang['no_sso']);
        }

        return $this->ask(fn (GockpitShop $shop) => $shop->link($this->number()));
    }

    /** An app password cannot open the panel as its administrator, so this leads to the sign-in page. */
    public function sso_root_panel_login(): string
    {
        return $this->ask(fn (GockpitShop $shop) => $shop->address() . '/login');
    }

    public function dashboard_data(): array
    {
        $o = $this->look();
        $most = fn (?array $o, string $key): int|string|null => $o === null ? null : ($o[$key] < 0 ? 'unlimited' : $o[$key]);

        return [
            'gauges' => [
                'disk' => ['used' => $o['disk'] ?? null, 'total' => $most($o, 'disk_limit'), 'unit' => 'MB'],
                'bandwidth' => ['used' => $o['traffic'] ?? null, 'total' => $most($o, 'traffic_limit'), 'unit' => 'MB'],
            ],
            'server_info' => [
                'username' => ['value' => $o['login'] ?? '-', 'copyable' => true],
                'panel' => ['value' => $o['panel'] ?? '-', 'link' => $o['panel'] ?? ''],
                'status' => ['value' => $o === null ? $this->lang['away'] : ($this->lang['state_' . $o['state']] ?? $o['state']), 'badge_color' => ($o['state'] ?? '') === 'ready' ? 'success' : 'warning'],
            ],
        ];
    }

    public function tool_data(string $tool, string $action = 'index', array $params = []): array
    {
        return [];
    }

    public function tool_action(string $tool, string $action, array $data = []): array
    {
        return [];
    }

    /** What is not known stays null: 0 would be billed as such. */
    public function metrics_usage(): array
    {
        $o = $this->look();

        return ['disk' => $o['disk'] ?? null, 'bandwidth' => $o['traffic'] ?? null];
    }

    public function metrics_usage_bulk(array $services = []): array
    {
        return [];
    }

    private function look(): ?array
    {
        try {
            return $this->shop()->show($this->number());
        } catch (GockpitError) {
            return null;
        }
    }

    private function number(): string
    {
        $id = (int) ($this->service['id'] ?? $this->order['id'] ?? 0);
        if ($id < 1) {
            throw new Exception($this->lang['no_order']);
        }

        return 'wisecp-' . $id;
    }

    private function shop(): GockpitShop
    {
        $s = $this->server;

        return new GockpitShop(($s['hostname'] ?? '') ?: ($s['ip'] ?? ''), $s['port'] ?? 0, ($s['access_hash'] ?? '') ?: ($s['password'] ?? ''), $s['fields']['fingerprint'] ?? '');
    }

    private function ask(callable $f): mixed
    {
        try {
            return $f($this->shop());
        } catch (GockpitError $e) {
            throw new Exception($e->getMessage());
        }
    }
}

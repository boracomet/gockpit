<?php
/**
 * Gockpit for Blesta: makes, pauses, changes and deletes accounts when an order says so. How to set it up stands in
 * README.md.
 */
class Gockpit extends Module
{
    public function __construct()
    {
        Language::loadLang('gockpit', null, dirname(__FILE__) . DS . 'language' . DS);
        Loader::loadComponents($this, ['Input']);
        $this->loadConfig(dirname(__FILE__) . DS . 'config.json');
        require_once dirname(__FILE__) . DS . 'apis' . DS . 'Gockpit.php';
    }

    // The servers

    public function manageModule($module, array &$vars)
    {
        return $this->page('manage', ['module' => $module]);
    }

    public function manageAddRow(array &$vars)
    {
        return $this->page('row', ['vars' => (object) $vars, 'title' => $this->_('Gockpit.row.add')]);
    }

    public function manageEditRow($module_row, array &$vars)
    {
        return $this->page('row', ['vars' => (object) ($vars ?: (array) $module_row->meta), 'title' => $this->_('Gockpit.row.edit')]);
    }

    public function addModuleRow(array &$vars)
    {
        $vars['port'] = (int) ($vars['port'] ?? 0) ?: 8443;
        $row = (object) ['meta' => (object) $vars];
        $this->ask($row, 'order_choices', function ($shop) {
            return $shop->choices();
        });
        if ($this->Input->errors()) {
            return;
        }
        $meta = [];
        foreach (['server_name', 'host', 'port', 'password', 'fingerprint'] as $key) {
            $meta[] = ['key' => $key, 'value' => trim((string) ($vars[$key] ?? '')), 'encrypted' => $key === 'password' ? 1 : 0];
        }
        return $meta;
    }

    public function editModuleRow($module_row, array &$vars)
    {
        if (($vars['password'] ?? '') === '') { // the form never shows it, so empty means it stays
            $vars['password'] = $module_row->meta->password;
        }
        return $this->addModuleRow($vars);
    }

    public function deleteModuleRow($module_row)
    {
    }

    public function getGroupOrderOptions()
    {
        return ['first' => $this->_('Gockpit.order.first'), 'roundrobin' => $this->_('Gockpit.order.roundrobin')];
    }

    // The packages

    public function getPackageFields($vars = null)
    {
        Loader::loadHelpers($this, ['Html']);
        $fields = new ModuleFields();
        $row = null;
        if (($vars->module_row ?? '') !== '' && is_numeric($vars->module_row ?? null)) {
            $row = $this->getModuleRow($vars->module_row);
        }
        if (!$row) {
            $rows = is_numeric($vars->module_group ?? null) ? $this->getModuleRows($vars->module_group) : $this->getModuleRows();
            $row = $rows[0] ?? null;
        }
        $choices = null;
        if ($row) {
            try {
                $choices = $this->shop($row)->choices();
            } catch (GockpitError $e) {
                $choices = null; // then the names are typed
            }
        }
        $this->pick($fields, 'package', $choices ? array_column($choices['packages'], 'name', 'name') : null, $vars);
        $this->pick($fields, 'app', $choices ? ['' => '-'] + array_column($choices['apps'], 'title', 'name') : null, $vars);
        $this->pick($fields, 'website', ['1' => $this->_('Gockpit.yes'), '0' => $this->_('Gockpit.no')], $vars);
        $this->pick($fields, 'locale', ['en' => 'English', 'tr' => 'Türkçe'], $vars);
        return $fields;
    }

    private function pick($fields, $key, $options, $vars)
    {
        $id = 'gockpit_' . $key;
        $label = $fields->label($this->_('Gockpit.package.' . $key), $id);
        $now = $vars->meta[$key] ?? null;
        $label->attach($options === null ? $fields->fieldText('meta[' . $key . ']', $now, ['id' => $id]) : $fields->fieldSelect('meta[' . $key . ']', $options, $now, ['id' => $id]));
        $fields->setField($label);
    }

    public function addPackage(?array $vars = null)
    {
        $this->Input->setRules(['meta[package]' => ['empty' => ['rule' => 'isEmpty', 'negate' => true, 'message' => $this->_('Gockpit.error.package')]]]);
        if (!$this->Input->validates($vars)) {
            return;
        }
        $meta = [];
        foreach ($vars['meta'] as $key => $value) {
            $meta[] = ['key' => $key, 'value' => $value, 'encrypted' => 0];
        }
        return $meta;
    }

    public function editPackage($package, ?array $vars = null)
    {
        return $this->addPackage($vars);
    }

    // The services

    public function getAdminAddFields($package, $vars = null)
    {
        return $this->serviceFields($vars, ['domain']);
    }

    public function getClientAddFields($package, $vars = null)
    {
        return $this->serviceFields($vars, ['domain']);
    }

    public function getAdminEditFields($package, $vars = null)
    {
        return $this->serviceFields($vars, ['password']);
    }

    private function serviceFields($vars, array $keys)
    {
        Loader::loadHelpers($this, ['Html']);
        $fields = new ModuleFields();
        foreach ($keys as $key) {
            $id = 'gockpit_' . $key;
            $label = $fields->label($this->_('Gockpit.service.' . $key), $id);
            $label->attach($key === 'password' ? $fields->fieldPassword($id, ['id' => $id]) : $fields->fieldText($id, $vars->{$id} ?? ($vars->domain ?? null), ['id' => $id]));
            $fields->setField($label);
        }
        return $fields;
    }

    public function validateService($package, ?array $vars = null)
    {
        $needs = ($package->meta->website ?? '0') === '1' || ($package->meta->app ?? '') !== '';
        $this->Input->setRules(['gockpit_domain' => ['format' => ['if_set' => !$needs, 'rule' => function ($domain) use ($needs) {
            return !$needs && trim((string) $domain) === '' || (bool) preg_match('/^([^\s.\/:@]+\.)+[^\s.\/:@]{2,}$/u', trim((string) $domain));
        }, 'message' => $this->_('Gockpit.error.domain')]]]);
        return $this->Input->validates($vars);
    }

    public function validateServiceEdit($service, ?array $vars = null)
    {
        return true;
    }

    public function addService($package, ?array $vars = null, $parent_package = null, $parent_service = null, $status = 'pending')
    {
        $domain = trim((string) ($vars['gockpit_domain'] ?? ''));
        // Blesta has no number for a service yet when this runs, so the order gets one of its own that is kept with it.
        $order = ($vars['gockpit_order'] ?? '') ?: 'blesta-' . bin2hex(random_bytes(8)) . '-0';
        $fields = ['gockpit_domain' => $domain, 'gockpit_order' => $order, 'gockpit_login' => '', 'gockpit_password' => ''];
        if (($vars['use_module'] ?? 'false') === 'true') {
            Loader::loadModels($this, ['Clients']);
            $client = $this->Clients->get($vars['client_id'] ?? 0);
            $meta = $package->meta;
            $app = (string) ($meta->app ?? '');
            $made = $this->ask($this->getModuleRow(), 'make_order', function ($shop) use ($client, $meta, $app, $order, $domain) {
                try {
                    return $shop->make([
                        'order' => $order,
                        'shop' => 'Blesta',
                        'email' => $client->email ?? '',
                        'name' => trim(($client->first_name ?? '') . ' ' . ($client->last_name ?? '')),
                        'package' => $meta->package,
                        'domain' => $app !== '' || ($meta->website ?? '0') === '1' ? $domain : '',
                        'app' => $app,
                        'locale' => ($meta->locale ?? '') === 'tr' ? 'tr' : 'en',
                    ]);
                } catch (GockpitError $e) {
                    try { // Blesta forgets this number, so nothing may stay behind it
                        $shop->remove($order);
                    } catch (GockpitError $x) {
                        // there was nothing yet
                    }
                    throw $e;
                }
            });
            if ($this->Input->errors()) {
                return;
            }
            $fields['gockpit_login'] = $made['login'];
            $fields['gockpit_password'] = $made['password'] ?? '';
        }
        return $this->fields($fields);
    }

    public function editService($package, $service, ?array $vars = null, $parent_package = null, $parent_service = null)
    {
        $now = $this->serviceFieldsToObject($service->fields);
        $new = (string) ($vars['gockpit_password'] ?? '');
        if ($new !== '' && $new !== ($now->gockpit_password ?? '') && ($vars['use_module'] ?? 'false') === 'true') {
            $this->ask($this->getModuleRow(), 'change_order', function ($shop) use ($now, $new) {
                $shop->change($now->gockpit_order, ['password' => $new]);
            });
            if ($this->Input->errors()) {
                return;
            }
        }
        return $this->fields(['gockpit_domain' => $now->gockpit_domain ?? '', 'gockpit_order' => $now->gockpit_order ?? '', 'gockpit_login' => $now->gockpit_login ?? '', 'gockpit_password' => $new !== '' ? $new : ($now->gockpit_password ?? '')]);
    }

    private function fields(array $all)
    {
        $out = [];
        foreach ($all as $key => $value) {
            $out[] = ['key' => $key, 'value' => $value, 'encrypted' => $key === 'gockpit_password' ? 1 : 0];
        }
        return $out;
    }

    public function suspendService($package, $service, $parent_package = null, $parent_service = null)
    {
        $this->about($service, 'pause_order', function ($shop, $order) {
            $shop->pause($order);
        });
        return null;
    }

    public function unsuspendService($package, $service, $parent_package = null, $parent_service = null)
    {
        $this->about($service, 'pause_order', function ($shop, $order) {
            $shop->resume($order);
        });
        return null;
    }

    public function cancelService($package, $service, $parent_package = null, $parent_service = null)
    {
        $this->about($service, 'remove_order', function ($shop, $order) {
            $shop->remove($order);
        });
        return null;
    }

    public function changeServicePackage($package_from, $package_to, $service, $parent_package = null, $parent_service = null)
    {
        if ($package_from->meta->package !== $package_to->meta->package) {
            $this->about($service, 'change_order', function ($shop, $order) use ($package_to) {
                $shop->change($order, ['package' => $package_to->meta->package]);
            });
        }
        return null;
    }

    // What people see

    public function getAdminTabs($package)
    {
        return ['tabAdminPanel' => $this->_('Gockpit.tab')];
    }

    public function getClientTabs($package)
    {
        return ['tabClientPanel' => ['name' => $this->_('Gockpit.tab'), 'icon' => 'fas fa-sign-in-alt']];
    }

    public function tabAdminPanel($package, $service, ?array $get = null, ?array $post = null, ?array $files = null)
    {
        return $this->tab($service, $post);
    }

    public function tabClientPanel($package, $service, ?array $get = null, ?array $post = null, ?array $files = null)
    {
        return $this->tab($service, $post);
    }

    /** One click into the panel. The link is made on the click: it works once, for two minutes. */
    private function tab($service, $post)
    {
        $open = $post['gockpit_open'] ?? '';
        if (in_array($open, ['panel', 'app'], true)) {
            $to = $this->about($service, 'order_link', function ($shop, $order) use ($open) {
                return $shop->link($order, $open);
            });
            if ($to) {
                header('Location: ' . $to);
                exit;
            }
        }
        $order = $this->about($service, 'show_order', function ($shop, $order) {
            return $shop->show($order);
        });
        return $this->page('tab', ['order' => $order]);
    }

    public function getAdminServiceInfo($service, $package)
    {
        return $this->page('info', ['fields' => $this->serviceFieldsToObject($service->fields)]);
    }

    public function getClientServiceInfo($service, $package)
    {
        return $this->getAdminServiceInfo($service, $package);
    }

    // The way to the panel

    private function shop($row)
    {
        $m = $row->meta;
        return new GockpitShop($m->host ?? '', $m->port ?? 0, $m->password ?? '', $m->fingerprint ?? '');
    }

    private function about($service, $name, callable $f)
    {
        $order = $this->serviceFieldsToObject($service->fields)->gockpit_order ?? '';
        return $this->ask($this->getModuleRow($service->module_row_id ?? null), $name, function ($shop) use ($f, $order) {
            return $f($shop, $order);
        });
    }

    private function ask($row, $name, callable $f)
    {
        try {
            if (!$row) {
                throw new GockpitError($this->_('Gockpit.error.row'));
            }
            $shop = $this->shop($row);
            $shop->log = function ($name, $fields, $answer, $hide) use ($row) {
                $this->log($row->meta->host . '|' . $name, str_replace($hide, '***', json_encode($fields)), 'input', true);
                $this->log($row->meta->host . '|' . $name, str_replace($hide, '***', $answer), 'output', true);
            };
            return $f($shop);
        } catch (GockpitError $e) {
            $this->Input->setErrors(['api' => ['response' => $e->getMessage()]]);
            return null;
        }
    }

    private function _($key)
    {
        return Language::_($key, true);
    }

    private function page($name, array $vars)
    {
        $this->view = new View($name, 'default');
        $this->view->base_uri = $this->base_uri;
        $this->view->setDefaultView('components' . DS . 'modules' . DS . 'gockpit' . DS);
        Loader::loadHelpers($this, ['Form', 'Html', 'Widget']);
        foreach ($vars as $key => $value) {
            $this->view->set($key, $value);
        }
        return $this->view->fetch();
    }
}

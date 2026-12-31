<?php

require_once 'modules/admin/models/ServerPlugin.php';
require_once __DIR__ . '/lib/Gockpit.php';

/**
 * Gockpit for Clientexec: makes, pauses, changes and deletes accounts when an order says so. How to set it up stands
 * in README.md. Written for PHP 7.4, which Clientexec 6 may still run on.
 */
class PluginGockpit extends ServerPlugin
{
    public $features = ['packageName' => true, 'testConnection' => true, 'showNameservers' => true, 'directlink' => true, 'admindirectlink' => false, 'upgrades' => true];

    public function getVariables()
    {
        return [
            lang('Name') => ['type' => 'hidden', 'description' => 'Used by CE to show the plugin', 'value' => 'Gockpit'],
            lang('Description') => ['type' => 'hidden', 'description' => lang('Description viewable by admin in server settings'), 'value' => lang('Gockpit web hosting panel')],
            lang('App Password') => ['type' => 'password', 'description' => lang('From the page Orders of the panel'), 'value' => '', 'encryptable' => true],
            lang('Port') => ['type' => 'text', 'description' => lang('Usually 8443'), 'value' => '8443'],
            lang('Key Fingerprint') => ['type' => 'text', 'description' => lang('sha256//…, only when the panel has no certificate of its own'), 'value' => ''],
            lang('Actions') => ['type' => 'hidden', 'description' => lang('Current actions that are active for this plugin per server'), 'value' => 'Create,Delete,Suspend,UnSuspend'],
            lang('reseller') => ['type' => 'hidden', 'description' => lang('Whether this server plugin can set reseller accounts'), 'value' => '1'],
            lang('package_vars') => ['type' => 'hidden', 'description' => lang('Whether package settings are set'), 'value' => '1'],
            lang('package_vars_values') => ['type' => 'hidden', 'description' => lang('Package settings'), 'value' => [
                'website' => ['type' => 'check', 'label' => 'Make the website', 'description' => lang('Also make a website for the domain of the order'), 'value' => '1'],
                'app' => ['type' => 'text', 'label' => 'Program', 'description' => lang('Installed into the website, such as wordpress'), 'value' => ''],
                'locale' => ['type' => 'dropdown', 'multiple' => false, 'getValues' => 'getLocales', 'label' => 'Language', 'description' => lang('Of the panel'), 'value' => 'en'],
            ]],
        ];
    }

    public function getLocales()
    {
        return ['en' => 'English', 'tr' => 'Türkçe'];
    }

    public function validateCredentials($args)
    {
        $name = preg_replace('/[^a-z0-9]/', '', strtolower((string) $args['package']['username']));
        return substr($name === '' || !ctype_alpha($name[0]) ? 'w' . $name : $name, 0, 16);
    }

    public function doCreate($args)
    {
        $p = new UserPackage($args['userPackageId']);
        $this->create($this->buildParams($p));
        return $p->getCustomField('Domain Name') . ' has been created.';
    }

    public function doUpdate($args)
    {
        $p = new UserPackage($args['userPackageId']);
        $this->update($this->buildParams($p, $args));
        return $p->getCustomField('Domain Name') . ' has been updated.';
    }

    public function doDelete($args)
    {
        $p = new UserPackage($args['userPackageId']);
        $this->delete($this->buildParams($p));
        return $p->getCustomField('Domain Name') . ' has been deleted.';
    }

    public function doSuspend($args)
    {
        $p = new UserPackage($args['userPackageId']);
        $this->suspend($this->buildParams($p));
        return $p->getCustomField('Domain Name') . ' has been suspended.';
    }

    public function doUnSuspend($args)
    {
        $p = new UserPackage($args['userPackageId']);
        $this->unsuspend($this->buildParams($p));
        return $p->getCustomField('Domain Name') . ' has been unsuspended.';
    }

    public function create($args)
    {
        $package = $args['package'];
        $client = $args['customer'];
        $options = $package['variables'] ?? [];
        $app = trim((string) ($options['app'] ?? ''));
        $this->ask(function ($shop) use ($args, $package, $client, $options, $app) {
            return $shop->make([
                'order' => $this->order($args),
                'shop' => 'Clientexec',
                'email' => $client['email'],
                'name' => trim(($client['first_name'] ?? '') . ' ' . ($client['last_name'] ?? '')),
                'short' => $package['username'],
                'password' => $package['password'],
                'package' => $package['name_on_server'],
                'domain' => $app !== '' || !empty($options['website']) ? $package['domain_name'] : '',
                'app' => $app,
                'locale' => ($options['locale'] ?? '') === 'tr' ? 'tr' : 'en',
            ]);
        }, $args);
    }

    public function update($args)
    {
        $new = array_intersect_key($args['changes'] ?? [], ['password' => 1, 'package' => 1]);
        if ($new) {
            $this->ask(function ($shop) use ($args, $new) {
                return $shop->change($this->order($args), $new);
            }, $args);
        }
    }

    public function delete($args)
    {
        $this->ask(function ($shop) use ($args) {
            return $shop->remove($this->order($args));
        }, $args);
    }

    public function suspend($args)
    {
        $this->ask(function ($shop) use ($args) {
            return $shop->pause($this->order($args));
        }, $args);
    }

    public function unsuspend($args)
    {
        $this->ask(function ($shop) use ($args) {
            return $shop->resume($this->order($args));
        }, $args);
    }

    public function testConnection($args)
    {
        $this->ask(function ($shop) {
            return $shop->choices();
        }, $args);
    }

    public function getAvailableActions($userPackage)
    {
        $args = $this->buildParams($userPackage);
        try {
            $state = $this->shop($args)->show($this->order($args))['state'];
        } catch (GockpitError $e) {
            return $e->status === 404 ? ['Create'] : [];
        }
        if ($state === 'gone' || $state === 'failed') {
            return $state === 'gone' ? ['Create'] : ['Create', 'Delete'];
        }
        return ['Delete', $state === 'paused' ? 'UnSuspend' : 'Suspend'];
    }

    public function getDirectLink($userPackage, $getRealLink = true, $fromAdmin = false, $isReseller = false)
    {
        $text = $this->user->lang('Open the panel');
        if ($fromAdmin) {
            return ['cmd' => 'panellogin', 'label' => $text];
        }
        $to = 'index.php?fuse=clients&controller=products&action=openpackagedirectlink&packageId=' . $userPackage->getId() . '&sessionHash=' . CE_Lib::getSessionHash();
        if ($getRealLink) { // the link works for two minutes, so it is made on the click
            $to = $this->dopanellogin(['userPackageId' => $userPackage->getId()]);
        }
        return ['fa' => 'fa fa-user fa-fw', 'link' => $to, 'text' => $text, 'form' => ''];
    }

    /** One click for the staff and for the client. */
    public function dopanellogin($args)
    {
        $args = $this->buildParams(new UserPackage($args['userPackageId']));
        return $this->ask(function ($shop) use ($args) {
            return $shop->link($this->order($args));
        }, $args);
    }

    private function order($args)
    {
        return 'clientexec-' . (int) $args['package']['id'];
    }

    private function shop($args)
    {
        $v = $args['server']['variables'];
        return new GockpitShop($v['ServerHostName'], $v['plugin_gockpit_Port'] ?? 0, $v['plugin_gockpit_App_Password'], $v['plugin_gockpit_Key_Fingerprint'] ?? '');
    }

    private function ask(callable $f, $args)
    {
        try {
            return $f($this->shop($args));
        } catch (GockpitError $e) {
            throw new CE_Exception($e->getMessage());
        }
    }
}

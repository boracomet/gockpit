<?php
/**
 * Gockpit for WHMCS: makes, pauses, changes and deletes accounts when an order, an invoice or a person says so.
 * How to set it up stands in README.md.
 */

if (!defined('WHMCS')) {
    exit('This file cannot be opened by itself.');
}

require_once __DIR__ . '/lib/Gockpit.php';

use WHMCS\Database\Capsule;

function gockpit_MetaData()
{
    return ['DisplayName' => 'Gockpit', 'APIVersion' => '1.1', 'RequiresServer' => true, 'DefaultSSLPort' => '8443', 'DefaultNonSSLPort' => '8443', 'ServiceSingleSignOnLabel' => 'Open the panel'];
}

function gockpit_ConfigOptions()
{
    return [
        'Package' => ['Type' => 'text', 'Size' => '25', 'Loader' => 'gockpit_Packages', 'SimpleMode' => true, 'Description' => 'Says how much the account may use'],
        'Program' => ['Type' => 'text', 'Size' => '25', 'Loader' => 'gockpit_Programs', 'SimpleMode' => true, 'Description' => 'Installed into the website, such as WordPress'],
        'Make the website' => ['Type' => 'yesno', 'SimpleMode' => true, 'Description' => 'Also make a website for the domain of the order'],
        'Language' => ['Type' => 'dropdown', 'SimpleMode' => true, 'Options' => ['en' => 'English', 'tr' => 'Türkçe'], 'Default' => 'en'],
    ];
}

/** The way to the panel. The app password stands in the field "Password" of the server, a fingerprint in "Access Hash". */
function gockpit_shop(array $params)
{
    $shop = new GockpitShop($params['serverhostname'] ?: $params['serverip'], $params['serverport'] ?? 0, $params['serverpassword'], $params['serveraccesshash'] ?? '');
    $shop->log = function ($name, $fields, $answer, $hide) {
        if (function_exists('logModuleCall')) {
            logModuleCall('gockpit', $name, $fields, $answer, null, $hide);
        }
    };
    return $shop;
}

/** What the panel knows this service by. */
function gockpit_order(array $params)
{
    return 'whmcs-' . (int) $params['serviceid'];
}

/** gockpit_try answers the way WHMCS wants it: "success", or what went wrong. */
function gockpit_try(callable $f)
{
    try {
        $f();
        return 'success';
    } catch (Throwable $e) {
        return $e->getMessage();
    }
}

function gockpit_Packages(array $params)
{
    return gockpit_shop($params)->packages();
}

function gockpit_Programs(array $params)
{
    return ['' => '-'] + array_column(gockpit_shop($params)->choices()['apps'], 'title', 'name');
}

function gockpit_CreateAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        $client = $params['clientsdetails'];
        $app = (string) ($params['configoption2'] ?? '');
        $site = $app !== '' || ($params['configoption3'] ?? '') === 'on';
        $made = gockpit_shop($params)->make([
            'order' => gockpit_order($params),
            'shop' => 'WHMCS',
            'email' => $client['email'],
            'name' => trim($client['firstname'] . ' ' . $client['lastname']),
            'short' => $params['username'],
            'password' => $params['password'],
            'package' => $params['configoption1'],
            'domain' => $site ? $params['domain'] : '',
            'app' => $app,
            'locale' => ($params['configoption4'] ?? '') === 'tr' ? 'tr' : 'en',
        ]);
        // The letters of WHMCS take these from the service.
        if (isset($params['model']) && is_object($params['model']) && isset($params['model']->serviceProperties)) {
            $params['model']->serviceProperties->save(array_filter(['Username' => $made['login'], 'Password' => $made['password'] ?? '']));
        }
    });
}

function gockpit_SuspendAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_shop($params)->pause(gockpit_order($params));
    });
}

function gockpit_UnsuspendAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_shop($params)->resume(gockpit_order($params));
    });
}

function gockpit_TerminateAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_shop($params)->remove(gockpit_order($params));
    });
}

function gockpit_ChangePassword(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_shop($params)->change(gockpit_order($params), ['password' => $params['password']]);
    });
}

function gockpit_ChangePackage(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_shop($params)->change(gockpit_order($params), ['package' => $params['configoption1']]);
    });
}

/** gockpit_ServiceSingleSignOn opens the panel of a client with one click, for the client and for the staff of the shop. */
function gockpit_ServiceSingleSignOn(array $params)
{
    try {
        return ['success' => true, 'redirectTo' => gockpit_shop($params)->link(gockpit_order($params))];
    } catch (Throwable $e) {
        return ['success' => false, 'errorMsg' => $e->getMessage()];
    }
}

function gockpit_ClientAreaAllowedFunctions()
{
    return ['Program'];
}

/** gockpit_Program opens the administration of the installed program. */
function gockpit_Program(array $params)
{
    return gockpit_try(function () use ($params) {
        $to = gockpit_shop($params)->link(gockpit_order($params), 'app');
        if (defined('GOCKPIT_STAND_IN')) {
            echo $to;
            return;
        }
        header('Location: ' . $to);
        exit;
    });
}

function gockpit_TestConnection(array $params)
{
    try {
        gockpit_shop($params)->choices();
        return ['success' => true, 'error' => ''];
    } catch (Throwable $e) {
        return ['success' => false, 'error' => $e->getMessage()];
    }
}

/** gockpit_UsageUpdate runs with the cron job of WHMCS and writes down disk space and traffic, in MB. */
function gockpit_UsageUpdate(array $params)
{
    return gockpit_try(function () use ($params) {
        $orders = gockpit_shop($params)->all();
        foreach (Capsule::table('tblhosting')->where('server', $params['serverid'])->get(['id', 'username']) as $row) {
            $o = $orders['whmcs-' . $row->id] ?? null;
            if ($o === null || $o['state'] === 'gone') {
                continue;
            }
            Capsule::table('tblhosting')->where('id', $row->id)->update([
                'diskusage' => (int) $o['disk'],
                'disklimit' => max(0, (int) $o['disk_limit']), // no limit is -1 here and 0 there
                'bwusage' => (int) $o['traffic'],
                'bwlimit' => max(0, (int) $o['traffic_limit']),
                'lastupdate' => Capsule::raw('now()'),
            ]);
        }
    });
}

/** gockpit_AdminServicesTabFields shows the staff how things stand, without passwords. */
function gockpit_AdminServicesTabFields(array $params)
{
    try {
        $o = gockpit_shop($params)->show(gockpit_order($params));
        $out = ['Panel' => $o['state'], 'Account' => $o['login'] ?? '', 'Website' => $o['site'] ?? '', 'Problem' => $o['error']['en'] ?? ''];
    } catch (Throwable $e) {
        $out = ['Panel' => $e->getMessage()];
    }
    return array_map(function ($x) {
        return htmlspecialchars((string) $x, ENT_QUOTES);
    }, array_filter($out));
}

function gockpit_ClientArea(array $params)
{
    $id = (int) $params['serviceid'];
    $button = '<a class="btn btn-primary" href="clientarea.php?action=productdetails&amp;id=' . $id . '&amp;dosinglesignon=1" target="_blank" rel="noopener">Open the panel</a>';
    if ((string) ($params['configoption2'] ?? '') !== '') {
        $button .= ' <a class="btn btn-default" href="clientarea.php?action=productdetails&amp;id=' . $id . '&amp;modop=custom&amp;a=Program" target="_blank" rel="noopener">Open the website\'s administration</a>';
    }
    return $button;
}

function gockpit_AdminLink(array $params)
{
    $host = $params['serverhostname'] ?: $params['serverip'];
    return '<a href="https://' . htmlspecialchars($host . ':' . ($params['serverport'] ?: 8443), ENT_QUOTES) . '/login" target="_blank" rel="noopener">Gockpit</a>';
}

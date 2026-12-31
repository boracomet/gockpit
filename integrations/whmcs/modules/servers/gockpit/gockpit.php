<?php
/**
 * Gockpit for WHMCS: makes, pauses, changes and deletes accounts when an order, an invoice or a person says so.
 * How to set it up stands in integrations/whmcs/README.md.
 */

if (!defined('WHMCS')) {
    exit('This file cannot be opened by itself.');
}

use WHMCS\Database\Capsule;

function gockpit_MetaData()
{
    return ['DisplayName' => 'Gockpit', 'APIVersion' => '1.1', 'RequiresServer' => true, 'DefaultSSLPort' => '8443', 'DefaultNonSSLPort' => '8443', 'ServiceSingleSignOnLabel' => 'Gockpit'];
}

function gockpit_ConfigOptions()
{
    return [
        'Package' => ['Type' => 'text', 'Size' => '25', 'Description' => 'The name of the package, as it stands in the panel'],
        'Kind' => ['Type' => 'dropdown', 'Options' => ['customer' => 'Customer', 'reseller' => 'Reseller'], 'Default' => 'customer'],
        'Make the website' => ['Type' => 'yesno', 'Description' => 'Also make an empty PHP website for the domain of the order'],
        'Language' => ['Type' => 'dropdown', 'Options' => ['en' => 'English', 'tr' => 'Türkçe'], 'Default' => 'en'],
    ];
}

/** Something the panel said no to. field names the value that is not right. */
class GockpitError extends Exception
{
    public $field = '';
}

/**
 * gockpit_call asks the panel for one thing. The app password stands in the field "Password" of the server. A panel whose
 * certificate nobody signed is believed only with the fingerprint of its key, in the field "Access Hash".
 */
function gockpit_call(array $params, $name, array $fields = [])
{
    $host = $params['serverhostname'] ?: $params['serverip'];
    $port = $params['serverport'] ?: 8443;
    $c = curl_init('https://' . $host . ':' . $port . '/api/' . $name);
    curl_setopt_array($c, [
        CURLOPT_POST => true,
        CURLOPT_POSTFIELDS => json_encode((object) $fields, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
        CURLOPT_HTTPHEADER => ['Content-Type: application/json', 'Accept: application/json', 'Authorization: Bearer ' . trim($params['serverpassword'])],
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_CONNECTTIMEOUT => 10,
        CURLOPT_TIMEOUT => 60,
        CURLOPT_PROTOCOLS => CURLPROTO_HTTPS,
        CURLOPT_SSL_VERIFYPEER => true,
        CURLOPT_SSL_VERIFYHOST => 2,
    ]);
    $pin = trim((string) ($params['serveraccesshash'] ?? ''));
    if ($pin !== '') {
        if (!preg_match('~^sha256//[A-Za-z0-9+/]{43}=$~', $pin)) {
            throw new GockpitError('The access hash has to be the fingerprint of the panel, sha256//…, or empty.');
        }
        // The key itself is checked, so it does not matter who signed the certificate or which name stands in it.
        curl_setopt_array($c, [CURLOPT_PINNEDPUBLICKEY => $pin, CURLOPT_SSL_VERIFYPEER => false, CURLOPT_SSL_VERIFYHOST => 0]);
    }
    $raw = curl_exec($c);
    $error = curl_error($c);
    $status = (int) curl_getinfo($c, CURLINFO_RESPONSE_CODE);
    unset($c);
    $out = is_string($raw) ? json_decode($raw, true) : null;
    if (function_exists('logModuleCall')) {
        $hide = [trim($params['serverpassword']), $fields['password'] ?? '', $out['data']['link'] ?? ''];
        logModuleCall('gockpit', $name, $fields, is_string($raw) ? $raw : $error, $out, array_values(array_filter($hide)));
    }
    if ($raw === false) {
        throw new GockpitError('The panel does not answer: ' . $error);
    }
    if ($status !== 200 || !is_array($out)) {
        $e = new GockpitError($out['error']['text'] ?? 'The panel answered with status ' . $status . '.');
        $e->field = (string) ($out['error']['field'] ?? '');
        throw $e;
    }
    // Work that went wrong in the background.
    if (isset($out['work']['error'])) {
        throw new GockpitError($out['work']['error']);
    }
    return $out;
}

/** gockpit_try answers the way WHMCS wants it: "success", or what went wrong. */
function gockpit_try(callable $f)
{
    try {
        $f();
        return 'success';
    } catch (Exception $e) {
        return $e->getMessage();
    }
}

/** gockpit_name makes a name the panel accepts: small letters and digits, a letter in front, at most 16. */
function gockpit_name(array $params)
{
    $name = preg_replace('/[^a-z0-9]/', '', strtolower((string) $params['username']));
    if ($name === '' || !ctype_alpha($name[0])) {
        $name = 'w' . $name;
    }
    return substr($name, 0, 16);
}

function gockpit_CreateAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        $client = $params['clientsdetails'];
        $name = gockpit_name($params);
        $new = [
            'email' => $client['email'],
            'name' => trim($client['firstname'] . ' ' . $client['lastname']),
            'short' => $name,
            'password' => $params['password'],
            'role' => $params['configoption2'] === 'reseller' ? 'reseller' : 'customer',
            'package' => $params['configoption1'],
            'locale' => $params['configoption4'] === 'tr' ? 'tr' : 'en',
        ];
        try {
            gockpit_call($params, 'make_account', $new);
        } catch (GockpitError $e) {
            if ($e->field !== 'email' || !filter_var($client['email'], FILTER_VALIDATE_EMAIL)) {
                throw $e;
            }
            // A client with a second order: every account signs in with an address of its own, and mail to this one still arrives.
            [$box, $domain] = explode('@', $client['email'], 2);
            $new['email'] = $box . '+' . $name . '@' . $domain;
            gockpit_call($params, 'make_account', $new);
        }
        if ($params['configoption3'] === 'on' && !empty($params['domain'])) {
            gockpit_call($params, 'make_site', ['domain' => $params['domain'], 'account' => $name]);
        }
    });
}

function gockpit_SuspendAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_call($params, 'pause_account', ['account' => gockpit_name($params), 'on' => true]);
    });
}

function gockpit_UnsuspendAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_call($params, 'pause_account', ['account' => gockpit_name($params), 'on' => false]);
    });
}

function gockpit_TerminateAccount(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_call($params, 'remove_account', ['account' => gockpit_name($params), 'confirm' => gockpit_name($params)]);
    });
}

function gockpit_ChangePassword(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_call($params, 'change_account', ['account' => gockpit_name($params), 'password' => $params['password']]);
    });
}

function gockpit_ChangePackage(array $params)
{
    return gockpit_try(function () use ($params) {
        gockpit_call($params, 'change_account', ['account' => gockpit_name($params), 'package' => $params['configoption1']]);
    });
}

/** gockpit_ServiceSingleSignOn opens the panel for a client who is signed in to WHMCS, without asking for the password again. */
function gockpit_ServiceSingleSignOn(array $params)
{
    try {
        return ['success' => true, 'redirectTo' => gockpit_call($params, 'sign_in_link', ['account' => gockpit_name($params)])['data']['link']];
    } catch (Exception $e) {
        return ['success' => false, 'errorMsg' => $e->getMessage()];
    }
}

function gockpit_TestConnection(array $params)
{
    try {
        gockpit_call($params, 'list_packages');
        return ['success' => true, 'error' => ''];
    } catch (Exception $e) {
        return ['success' => false, 'error' => $e->getMessage()];
    }
}

/** gockpit_UsageUpdate runs with the cron job of WHMCS and writes down disk space and traffic, in MB. */
function gockpit_UsageUpdate(array $params)
{
    return gockpit_try(function () use ($params) {
        $limits = array_column(gockpit_call($params, 'list_accounts'), 'limits', 'account');
        foreach (Capsule::table('tblhosting')->where('server', $params['serverid'])->get(['id', 'username']) as $row) {
            $name = gockpit_name(['username' => $row->username]);
            if (!isset($limits[$name])) {
                continue; // not made yet, or deleted
            }
            $used = array_column(gockpit_call($params, 'show_account', ['account' => $name])['used'], 'used', 'key');
            Capsule::table('tblhosting')->where('id', $row->id)->update([
                'diskusage' => (int) ($used['disk'] ?? 0),
                'disklimit' => max(0, (int) $limits[$name]['disk']), // no limit is -1 here and 0 there
                'bwusage' => (int) ($used['traffic'] ?? 0),
                'bwlimit' => max(0, (int) $limits[$name]['traffic']),
                'lastupdate' => Capsule::raw('now()'),
            ]);
        }
    });
}

/** gockpit_panel is the address of the panel, for the links below. */
function gockpit_panel(array $params)
{
    return htmlspecialchars('https://' . ($params['serverhostname'] ?: $params['serverip']) . ':' . ($params['serverport'] ?: 8443) . '/login', ENT_QUOTES);
}

function gockpit_ClientArea(array $params)
{
    return '<a class="btn btn-primary" href="' . gockpit_panel($params) . '" target="_blank" rel="noopener">Gockpit</a>';
}

function gockpit_AdminLink(array $params)
{
    return '<a href="' . gockpit_panel($params) . '" target="_blank" rel="noopener">Gockpit</a>';
}

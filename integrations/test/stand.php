<?php
/**
 * Goes through the life of an order with one of the modules, with stand-ins for the billing program around it. They
 * know only what the modules use, and are written after the manuals: this does not prove that a module works in the
 * real program. Against a real panel: HOST= PORT= APP= PIN= PACKAGE= LARGER= php stand.php whmcs|hostbill|…
 */
error_reporting(E_ALL);
set_error_handler(function ($no, $text, $file, $line) {
    fwrite(STDERR, "$text in $file:$line\n");
    exit(3);
});
[$host, $port, $app, $pin, $package, $larger] = array_map('getenv', ['HOST', 'PORT', 'APP', 'PIN', 'PACKAGE', 'LARGER']);
$root = getenv('ROOT') ?: dirname(__DIR__);
$name = $argv[1];
$n = getenv('N') ?: '7';
$mail = "$name$n@shops.example";
$domain = "$name$n.shops.example";

function good($what, $x)
{
    echo ($x ? 'ok   ' : 'BAD  ') . $what . "\n";
    if (!$x) {
        $GLOBALS['bad'] = true;
    }
}

function lang($s) { return $s; }

switch ($name) {
    case 'whmcs':
        define('WHMCS', true);
        define('GOCKPIT_STAND_IN', true);
        eval('namespace WHMCS\Database; class Capsule { public static $rows = [], $out = []; private $id; static function table($t) { return new self; } static function raw($s) { return $s; }
            function where($k, $v) { if ($k === "id") { $this->id = $v; } return $this; } function get($c) { return self::$rows; } function update($v) { self::$out[$this->id] = $v; } }');
        require "$root/whmcs/modules/servers/gockpit/gockpit.php";
        class Kept { public $all = []; function save($x) { $this->all = $x + $this->all; } }
        $model = (object) ['serviceProperties' => new Kept];
        $p = ['serverhostname' => $host, 'serverip' => '', 'serverport' => $port, 'serverpassword' => $app, 'serveraccesshash' => $pin, 'serverid' => 1, 'serviceid' => $n, 'username' => 'whm' . $n, 'password' => 'Uzun-Fincan-81', 'domain' => $domain,
            'configoption1' => $package, 'configoption2' => '', 'configoption3' => 'on', 'configoption4' => 'tr', 'model' => $model, 'clientsdetails' => ['email' => $mail, 'firstname' => 'Ada', 'lastname' => 'Söz']];
        $do = fn ($f, $x = []) => call_user_func('gockpit_' . $f, $x + $p);
        $life = [
            'test' => fn () => $do('TestConnection')['success'] && !$do('TestConnection', ['serverpassword' => 'gp_no'])['success'],
            'packages' => fn () => isset($do('Packages')[$package]),
            'make' => fn () => $do('CreateAccount') === 'success' && $model->serviceProperties->all['Username'] === $mail,
            'again' => fn () => $do('CreateAccount') === 'success',
            'link' => fn () => $do('ServiceSingleSignOn')['redirectTo'],
            'pause' => fn () => $do('SuspendAccount') === 'success' && $do('SuspendAccount') === 'success' && !$do('ServiceSingleSignOn')['success'],
            'resume' => fn () => $do('UnsuspendAccount') === 'success',
            'larger' => fn () => $do('ChangePackage', ['configoption1' => $larger]) === 'success',
            'password' => fn () => $do('ChangePassword', ['password' => 'Yeni-Fincan-92']) === 'success' && $do('ChangePassword', ['password' => '12345678']) !== 'success',
            'usage' => function () use ($do, $n) {
                \WHMCS\Database\Capsule::$rows = [(object) ['id' => (int) $n, 'username' => 'x']];
                return $do('UsageUpdate') === 'success' && isset(\WHMCS\Database\Capsule::$out[(int) $n]['disklimit']);
            },
            'pages' => fn () => strpos($do('ClientArea'), 'dosinglesignon') && isset($do('AdminServicesTabFields')['Account']),
            'remove' => fn () => $do('TerminateAccount') === 'success',
        ];
        break;

    case 'fossbilling':
        if ($real = getenv('FOSSBILLING')) { // the folder of a real one: its own classes take the place of the stand-ins
            require "$real/vendor/autoload.php";
            define("PATH_CONFIG", "$real/config-sample.php"); defined("DEBUG") || define("DEBUG", false);
            foreach (['Exception', 'Manager', 'Client', 'Package', 'Account'] as $x) {
                class_exists("Server_$x") || require "$real/library/Server/$x.php";
            }
            require "$root/fossbilling/library/Server/Manager/Gockpit.php";
            $plan = fn ($x) => (new Server_Package)->setName($x)->setCustomValues(['website' => '1', 'locale' => 'tr']);
            $a = (new Server_Account)->setUsername('foss' . $n)->setPassword('Uzun-Fincan-81')->setDomain($domain)->setClient((new Server_Client)->setEmail($mail)->setFullName('Ada Söz'))->setPackage($plan($package));
        } else {
            eval('class Server_Exception extends Exception { function __construct($m, $v = null) { parent::__construct(strtr($m, $v ?? [])); } }
            abstract class Server_Manager { public $_config; function __construct($c) { $this->_config = $c; $this->init(); } }
            class Any { public $x; function __construct($x) { $this->x = $x; } function __call($f, $a) { return $this->x[$f] ?? null; } }
            class Server_Account extends Any {}
            class Server_Package extends Any { function getCustomValue(string $k): ?string { return ["website" => "1", "locale" => "tr"][$k] ?? null; } }');
            require "$root/fossbilling/library/Server/Manager/Gockpit.php";
            $plan = fn ($x) => new Server_Package(['getName' => $x]);
            $a = new Server_Account(['getUsername' => 'foss' . $n, 'getPassword' => 'Uzun-Fincan-81', 'getDomain' => $domain, 'getClient' => new Any(['getEmail' => $mail, 'getFullName' => 'Ada Söz']), 'getPackage' => $plan($package)]);
        }
        $at = ['host' => $host, 'ip' => '', 'port' => $port, 'password' => $app, 'username' => $pin];
        $m = new Server_Manager_Gockpit($at);
        $fails = function ($f) { try { $f(); return false; } catch (Server_Exception $e) { return $e->getMessage() !== ''; } };
        $life = [
            'test' => fn () => $m->testConnection() && $fails(fn () => (new Server_Manager_Gockpit(['password' => 'gp_no'] + $at))->testConnection()),
            'form' => fn () => $m::getForm()['form'] !== [] && preg_match('/^[a-z][a-z0-9]{4,15}$/', $m->generateUsername('3-kahve.example')),
            'make' => fn () => $m->createAccount($a), 'again' => fn () => $m->createAccount($a),
            'link' => fn () => $m->getLoginUrl($a),
            'plain' => fn () => $m->getLoginUrl(null) === "https://$host:$port/login",
            'pause' => fn () => $m->suspendAccount($a), 'resume' => fn () => $m->unsuspendAccount($a),
            'larger' => fn () => $m->changeAccountPackage($a, $plan($larger)),
            'password' => fn () => $m->changeAccountPassword($a, 'Yeni-Fincan-92') && $fails(fn () => $m->changeAccountPassword($a, '12345678')),
            'same' => fn () => $m->synchronizeAccount($a) == $a,
            'remove' => fn () => $m->cancelAccount($a),
        ];
        break;

    case 'hostbill':
        abstract class HostingModule { public $errors = [], $account_details, $client_data; function addError($e) { $this->errors[] = $e; } function set($k, $o, $v) { $this->$k[$o]['value'] = $v; } function got($k, $o) { return $this->$k[$o]['value']; } }
        abstract class HostingWidget {}
        abstract class HBController { public $module, $template; }
        define('APPDIR_MODULES', '/');
        $d = "$root/hostbill/includes/modules/Hosting/gockpit";
        require "$d/class.gockpit.php";
        require "$d/widgets/gockpit/widget.gockpit.php";
        require "$d/admin/class.gockpit_controller.php";
        $_SERVER['REQUEST_METHOD'] = 'GET';
        $new = function ($password) use ($host, $port, $pin, $n, $mail, $domain, $package) {
            $m = new gockpit;
            $m->connect(['hostname' => $host, 'ip' => '', 'password' => $password, 'field1' => $port, 'field2' => $pin]);
            $m->account_details = ['id' => $n];
            $m->client_data = ['email' => $mail, 'firstname' => 'Ada', 'lastname' => 'Söz'];
            foreach (['option1' => 'host' . $n, 'option2' => 'Uzun-Fincan-81', 'option3' => $domain] as $k => $v) {
                $m->set('details', $k, $v);
            }
            $m->set('options', 'option1', $package);
            return $m;
        };
        $m = $new($app);
        $life = [
            'test' => fn () => $m->testConnection() && ($x = $new('gp_no')) && !$x->testConnection() && $x->errors,
            'packages' => fn () => in_array([$package, $package], $m->getPackages()) && count($m->getPrograms()) > 10,
            'make' => fn () => $m->Create() && $m->got('details', 'option1') === $mail, 'again' => fn () => $m->Create(),
            'link' => fn () => $m->signIn(),
            'pages' => function () use ($m) {
                [$file, $vars] = (new widget_gockpit)->clientFunction($m);
                return $file === 'gockpit.tpl' && isset($vars['gockpit']['login']) && !isset($vars['gockpit']['password']);
            },
            'pause' => fn () => $m->Suspend() && $m->getSynchInfo() === ['suspended' => true], 'resume' => fn () => $m->Unsuspend() && $m->getSynchInfo() === ['suspended' => false],
            'larger' => function () use ($m, $larger) { $m->set('options', 'option1', $larger); return $m->ChangePackage(); },
            'password' => fn () => $m->ChangePassword('Yeni-Fincan-92') && !$m->ChangePassword('12345678'),
            'remove' => fn () => $m->Terminate(),
        ];
        break;

    case 'clientexec':
        $lib = sys_get_temp_dir() . '/gockpit-stand-' . getmypid();
        mkdir("$lib/modules/admin/models", 0700, true);
        file_put_contents("$lib/modules/admin/models/ServerPlugin.php", '<?php abstract class ServerPlugin { public $user; function buildParams($p, $a = []) { return $GLOBALS["params"] + $a; } }');
        set_include_path($lib);
        class CE_Exception extends Exception {}
        class CE_Lib { static function getSessionHash() { return 'x'; } }
        class UserPackage { function __construct($id) {} function getId() { return 1; } function getCustomField($k) { return 'x'; } }
        require "$root/clientexec/plugins/server/gockpit/PluginGockpit.php";
        unlink("$lib/modules/admin/models/ServerPlugin.php");
        array_map('rmdir', ["$lib/modules/admin/models", "$lib/modules/admin", "$lib/modules", $lib]);
        $m = new PluginGockpit;
        $m->user = new class { function lang($s) { return $s; } };
        $params = ['server' => ['variables' => ['ServerHostName' => $host, 'plugin_gockpit_Port' => $port, 'plugin_gockpit_App_Password' => $app, 'plugin_gockpit_Key_Fingerprint' => $pin]],
            'package' => ['id' => $n, 'username' => 'ce' . $n, 'password' => 'Uzun-Fincan-81', 'domain_name' => $domain, 'name_on_server' => $package, 'variables' => ['website' => '1', 'locale' => 'tr']], 'customer' => ['email' => $mail, 'first_name' => 'Ada', 'last_name' => 'Söz']];
        $id = ['userPackageId' => 1];
        $can = fn () => $m->getAvailableActions(new UserPackage(1));
        $fails = function ($f) { try { $f(); return false; } catch (CE_Exception $e) { return $e->getMessage() !== ''; } };
        $life = [
            'test' => function () use ($m, $params, $fails) { $m->testConnection($params); $params['server']['variables']['plugin_gockpit_App_Password'] = 'gp_no'; return $fails(fn () => $m->testConnection($params)); },
            'form' => fn () => $m->getVariables()['package_vars_values']['value']['locale'] && $can() === ['Create'],
            'make' => fn () => $m->doCreate($id), 'again' => fn () => $m->doCreate($id),
            'link' => fn () => $m->getDirectLink(new UserPackage(1))['link'],
            'staff' => fn () => $m->getDirectLink(new UserPackage(1), false, true)['cmd'] === 'panellogin' && $m->dopanellogin($id),
            'pause' => fn () => $m->doSuspend($id) && $can() === ['Delete', 'UnSuspend'], 'resume' => fn () => $m->doUnSuspend($id) && $can() !== ['Delete', 'UnSuspend'],
            'larger' => fn () => $m->doUpdate($id + ['changes' => ['package' => $larger]]),
            'password' => fn () => $m->doUpdate($id + ['changes' => ['password' => 'Yeni-Fincan-92']]) && $fails(fn () => $m->doUpdate($id + ['changes' => ['password' => '12345678']])),
            'remove' => fn () => $m->doDelete($id),
        ];
        break;

    case 'wisecp':
        abstract class ServerModule { public $server, $service, $product, $user, $order, $options, $lang; function __construct($s) { $this->define_server_info($s); } function encode_str($s) { return base64_encode($s); } function client_sso_allowed() { return true; } abstract protected function define_server_info(array $server = []): void; }
        $d = "$root/wisecp/coremio/modules/Servers/Gockpit";
        require "$d/Gockpit.php";
        $new = function ($hash) use ($d, $host, $port, $pin, $n, $mail, $domain, $package) {
            $m = new WISECP\Modules\Servers\Gockpit(['hostname' => $host, 'ip' => '', 'port' => $port, 'access_hash' => $hash, 'fields' => ['fingerprint' => $pin]]);
            $m->lang = require "$d/lang/tr.php";
            $m->service = ['id' => $n];
            $m->user = ['email' => $mail, 'full_name' => 'Ada Söz'];
            $m->options = ['domain' => $domain, 'creation_info' => ['package' => $package, 'website' => '1', 'locale' => 'tr']];
            return $m;
        };
        $m = $new($app);
        $fails = function ($f) { try { $f(); return false; } catch (Exception $e) { return $e->getMessage() !== ''; } };
        $life = [
            'test' => fn () => $m->test_connect() && $fails(fn () => $new('gp_no')->test_connect()),
            'words' => fn () => array_keys(require "$d/lang/tr.php") === array_keys(require "$d/lang/en.php") && (require "$d/config.php")['type'] === 'hosting',
            'packages' => fn () => isset($m->product_configuration()['package']['options'][$package]) && $new('gp_no')->product_configuration()['package']['type'] === 'text',
            'make' => fn () => $m->create()['login']['username'] === $mail, 'again' => fn () => $m->create(),
            'link' => fn () => $m->sso_panel_login(),
            'pause' => fn () => $m->suspend(), 'resume' => fn () => $m->unsuspend(),
            'larger' => fn () => $m->upgrade(['module_data' => ['package' => $larger]]),
            'password' => fn () => $m->change_password('Yeni-Fincan-92') && $fails(fn () => $m->change_password('12345678')),
            'usage' => fn () => is_int($m->metrics_usage()['disk']) && $new('gp_no')->metrics_usage()['disk'] === null && $m->dashboard_data()['gauges']['disk'],
            'remove' => fn () => $m->cancel(),
        ];
        break;

    case 'blesta':
        define('DS', '/');
        $d = "$root/blesta/components/modules/gockpit";
        class Language { static $all = []; static function loadLang($f, $x, $dir) { $lang = []; include $dir . 'en_us/' . $f . '.php'; self::$all = $lang; } static function _($k, $r) { return self::$all[$k] ?? trigger_error("no words for $k"); } }
        class Any { public $asked = []; function __call($f, $a) { $this->asked[] = [$f, $a]; return $f === 'label' ? $this : ($f === 'safe' ? htmlspecialchars((string) $a[0]) : ''); } }
        class ModuleFields extends Any {}
        class Input { public $bad = false, $rules; function errors() { return $this->bad; } function setErrors($e) { $this->bad = $e; } function setRules($r) { $this->rules = $r; }
            function validates($v) { foreach ($this->rules as $k => $all) { foreach ($all as $r) { if ($r['rule'] instanceof Closure && !$r['rule']($v[$k] ?? null) || $r['rule'] === 'isEmpty' && empty($v['meta']['package'])) { return false; } } } return true; } }
        class Clients { function get($id) { return (object) ['email' => $GLOBALS['mail'], 'first_name' => 'Ada', 'last_name' => 'Söz']; } }
        class Loader { static function loadComponents($o, $n) { $o->Input = new Input; } static function loadHelpers($o, $n) { $o->Form = $o->Html = new Any; } static function loadModels($o, $n) { $o->Clients = new Clients; } }
        class View { public $base_uri, $Form, $Html; private $v = [], $n; function __construct($n) { $this->n = $n; $this->Form = $this->Html = new Any; } function setDefaultView($p) {} function set($k, $v) { $this->v[$k] = $v; }
            function _($k, $return = false) { $t = Language::_($k, true); if ($return) { return $t; } echo $t; } function fetch() { extract($this->v); ob_start(); include $GLOBALS['d'] . '/views/default/' . $this->n . '.pdt'; return ob_get_clean(); } }
        #[AllowDynamicProperties]
        abstract class Module { public $row, $base_uri = '/'; function loadConfig($f) { json_decode(file_get_contents($f), false, 9, JSON_THROW_ON_ERROR); } function getModuleRow($x = null) { return $this->row; } function getModuleRows($x = null) { return [$this->row]; }
            function log($u, $t, $w, $ok) { if (strpos($t, $GLOBALS['app']) !== false || strpos($t, 'Fincan') !== false || strpos($t, 'word=') !== false) { trigger_error('a secret in the log: ' . $u); } }
            function serviceFieldsToObject($f) { $o = new stdClass; foreach ($f as $x) { $o->{$x['key']} = $x['value']; } return $o; } }
        require "$d/gockpit.php";
        $m = new Gockpit;
        $vars = ['server_name' => 'P', 'host' => $host, 'port' => $port, 'password' => $app, 'fingerprint' => $pin];
        $m->row = (object) ['id' => 1, 'meta' => (object) $vars];
        $pack = fn ($x) => (object) ['meta' => (object) ['package' => $x, 'website' => '1', 'locale' => 'tr', 'app' => '']];
        $service = (object) ['id' => 1, 'module_row_id' => 1, 'fields' => []]; // arrow functions keep the object, not what is in it
        $fine = fn ($x = true) => $x !== false && !$m->Input->bad;
        $wrong = function () use ($m) { $b = (bool) $m->Input->bad; $m->Input->bad = false; return $b; };
        $life = [
            'test' => function () use ($m, $vars, $wrong) { $x = ['password' => 'gp_no'] + $vars; $m->addModuleRow($x); return $wrong() && count($m->addModuleRow($vars)) === 5; },
            'packages' => fn () => $m->getPackageFields((object) ['module_row' => '1', 'meta' => []]) && $fine(count($m->addPackage(['meta' => ['package' => $package]])) === 1) && $m->addPackage(['meta' => []]) === null,
            'words' => function () use ($d) { $lang = []; include "$d/language/tr_tr/gockpit.php"; return array_keys($lang) === array_keys(Language::$all); },
            'check' => fn () => $m->validateService($pack($package), ['gockpit_domain' => 'kahve.example']) && !$m->validateService($pack($package), ['gockpit_domain' => 'https://x']),
            'make' => function () use ($m, $pack, $package, $domain, $service, $fine) { $f = $m->addService($pack($package), ['use_module' => 'true', 'client_id' => 1, 'gockpit_domain' => $domain]); $service->fields = $f; return $fine() && count($f) === 4; },
            'nothing stays behind' => function () use ($m, $pack, $package, $domain, $wrong, $host, $port, $app, $pin) {
                $m->addService($pack($package), ['use_module' => 'true', 'client_id' => 1, 'gockpit_domain' => $domain]); // the domain is taken
                $bad = $wrong();
                foreach (range(1, 20) as $i) {
                    $left = array_filter((new GockpitShop($host, $port, $app, $pin))->all(), fn ($o) => $o['shop'] === 'Blesta' && $o['state'] !== 'gone');
                    if (count($left) === 1) { return $bad; }
                    sleep(1);
                }
                return false;
            },
            'link' => fn () => (new GockpitShop($host, $port, $app, $pin))->link($m->serviceFieldsToObject($service->fields)->gockpit_order),
            'pages' => fn () => strpos($m->tabClientPanel($pack($package), $service), 'gockpit_open') && $m->getAdminServiceInfo($service, null) && $m->manageAddRow($vars) && $m->manageModule((object) ['id' => 1, 'rows' => [$m->row]], $vars),
            'pause' => fn () => $fine($m->suspendService(null, $service) === null), 'resume' => fn () => $fine($m->unsuspendService(null, $service) === null),
            'larger' => fn () => $fine($m->changeServicePackage($pack($package), $pack($larger), $service) === null),
            'password' => function () use ($m, $service, $fine, $wrong) { $f = $m->editService(null, $service, ['use_module' => 'true', 'gockpit_password' => 'Yeni-Fincan-92']); $ok = $fine() && count($f) === 4; $m->editService(null, $service, ['use_module' => 'true', 'gockpit_password' => '12345678']); return $ok && $wrong(); },
            'remove' => fn () => $fine($m->cancelService(null, $service) === null),
        ];
        break;

    case 'php':
        require "$root/php/Gockpit.php";
        $m = new GockpitShop($host, $port, $app, $pin);
        $fails = function ($f, $field = '') { try { $f(); return false; } catch (GockpitError $e) { return $field === '' || $e->field === $field; } };
        $life = [
            'test' => fn () => $m->choices()['program'] && $fails(fn () => (new GockpitShop($host, $port, $app, 'sha256//' . str_repeat('A', 43) . '='))->choices()) && $fails(fn () => (new GockpitShop($host, $port, $app))->choices()),
            'make' => fn () => ($o = $m->make(['order' => "own-$n", 'email' => $mail, 'package' => $package, 'domain' => $domain, 'locale' => 'tr'])) && strpos($o['letter']['text'], $o['password']) && $o['login'] === $mail,
            'again' => fn () => $m->make(['order' => "own-$n", 'email' => $mail, 'package' => $package])['login'] === $mail,
            'ready' => fn () => $m->wait("own-$n", 120)['state'] === 'ready',
            'link' => fn () => $m->link("own-$n", 'files'),
            'more' => function () use ($m, $n) { $a = $m->show("own-$n")['disk_limit']; $m->more("own-$n", ['disk' => 1024]); return $a > 0 && $m->show("own-$n")['disk_limit'] === $a + 1024; },
            'pause' => fn () => $m->pause("own-$n") ?? $m->show("own-$n")['state'] === 'paused', 'resume' => fn () => $m->resume("own-$n") ?? true,
            'refused' => fn () => $fails(fn () => $m->make(['order' => "own-x$n", 'email' => $mail, 'package' => 'Yok']), 'package') && $fails(fn () => $m->call('list_accounts')) && $fails(fn () => $m->link("own-$n", '//evil.example')),
            'signature' => fn () => GockpitShop::genuine('t=' . ($t = time()) . ',v1=' . hash_hmac('sha256', "$t.{}", 's'), '{}', 's') && !GockpitShop::genuine("t=$t,v1=" . str_repeat('0', 64), '{}', 's'),
            'remove' => fn () => $m->remove("own-$n") ?? $m->remove("own-$n") ?? $m->show("own-$n")['state'] === 'gone',
        ];
        break;
}
$bad = false;
foreach ($life as $what => $f) {
    try {
        $x = $f();
    } catch (Throwable $e) {
        $x = false;
        echo get_class($e) . ': ' . $e->getMessage() . "\n";
    }
    if ($what === 'link') {
        good($what, is_string($x) && strpos($x, "/login/link?word="));
        echo 'link ' . $x . "\n";
        continue;
    }
    good($what, $x);
    if (!$x && isset($m->errors)) { echo implode("\n", $m->errors) . "\n"; }
    if (!$x && isset($m->Input->bad)) { echo json_encode($m->Input->bad) . "\n"; }
}
exit($bad ? 1 : 0);

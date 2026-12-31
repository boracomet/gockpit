<?php
// whmcs.php FILE NAME [JSON]: calls a function of the module for WHMCS with what WHMCS would hand over. The rest of WHMCS is made up.
namespace WHMCS\Database {
    class Capsule
    {
        public static $rows = [];
        public static $saved = [];
        private $id;
        public static function table($t) { return new self(); }
        public static function raw($s) { return $s; }
        public function where($k, $v) { if ($k === 'id') { $this->id = $v; } return $this; }
        public function get($c) { return self::$rows; }
        public function update(array $v) { self::$saved[$this->id] = $v; return 1; }
    }
}
namespace {
    define('WHMCS', true);
    function logModuleCall($module, $action, $request, $response, $data, $hide) { foreach ($hide as $h) { if ($h !== '' && strlen($h) < 4) { exit('hides too much'); } } }
    require $argv[1];
    $params = json_decode($argv[3] ?? '{}', true) + ['serverid' => 1, 'serverhostname' => '127.0.0.1', 'serverip' => '127.0.0.1', 'serverport' => '8443', 'serverpassword' => getenv('APP'), 'serveraccesshash' => getenv('PIN'), 'username' => 'shop1', 'password' => 'Kahve-Fincan-91', 'domain' => 'shop.lab.test', 'configoption1' => 'Starter', 'configoption2' => 'customer', 'configoption3' => 'on', 'configoption4' => 'en', 'clientsdetails' => ['email' => 'shop@lab.test', 'firstname' => 'Shop', 'lastname' => 'Owner']];
    \WHMCS\Database\Capsule::$rows = [(object) ['id' => 7, 'username' => 'shop1'], (object) ['id' => 8, 'username' => 'gone']];
    $out = ('gockpit_' . $argv[2])($params);
    echo is_array($out) ? json_encode($out) : $out, "\n";
    if ($argv[2] === 'UsageUpdate') { echo json_encode(\WHMCS\Database\Capsule::$saved), "\n"; }
}

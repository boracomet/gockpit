<?php
// Written by the panel. It opens one database for one person. Which one, and how to get in, comes with every request
// from the panel; it stands in no file, no address and no cookie.
$driver = $_SERVER['VISIT_DRIVER'];
$name = $_SERVER['VISIT_DB'];

if (isset($_POST['logout'])) {
	header('Location: ./.end', true, 303);
	exit;
}

$others = array_diff(array('server', 'pgsql', 'mongo', 'sqlite', 'mssql', 'oracle'), array($driver));
$right = isset($_GET['username']) && $_GET['username'] === $name && (!isset($_GET['db']) || $_GET['db'] === $name)
	&& ($driver == 'server' ? !isset($_GET['server']) : isset($_GET[$driver]) && $_GET[$driver] === '')
	&& !array_intersect_key($_GET, array_flip($others));
if (!$right && !isset($_GET['file'])) {
	header('Location: ./?' . ($driver == 'server' ? '' : "$driver=&") . 'username=' . rawurlencode($name) . '&db=' . rawurlencode($name), true, 303);
	exit;
}

function adminer_object() {
	$driver = $_SERVER['VISIT_DRIVER'];
	$name = $_SERVER['VISIT_DB'];
	if ($driver == 'mongo') {
		putenv('MONGO_AUTH_SOURCE=' . $name);
		include __DIR__ . '/mongo.php';
	}
	// Adminer wants somebody who has signed in. The panel has already looked after that, so any word will do here.
	if (!isset($_SESSION['pwds'][$driver][''][$name]) || !isset($_COOKIE['adminer_key'])) {
		Adminer\set_password($driver, '', $name, 'panel');
		$_SESSION['db'][$driver][''][$name][$name] = true;
	}

	class Visit extends Adminer\Adminer {
		function credentials() {
			return array($_SERVER['VISIT_HOST'], $_SERVER['VISIT_USER'], $_SERVER['VISIT_PASSWORD']);
		}

		function serverName($server) {
			return Adminer\h($_SERVER['VISIT_TITLE']);
		}

		function databases($flush = true) {
			return array($_SERVER['VISIT_DB']);
		}

		function login($login, $password) {
			return true;
		}

		function verifyVersion() {
			return false;
		}

		function donation() {
			return '';
		}

		function pluginsLinks() {
		}

		function serviceWorker() {
		}

		function manifest() {
			return array();
		}
	}
	return new Visit;
}

include __DIR__ . '/adminer.php';

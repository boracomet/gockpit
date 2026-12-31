<?php
// Written by the panel. phpMyAdmin opens one database for one person. Which one, and how to get in, comes with every
// request from the panel; it stands in no file, no address and no cookie.
$cfg['Servers'][1] = [
	'auth_type' => 'config',
	'host' => 'localhost',
	'socket' => $_SERVER['VISIT_SOCKET'] ?? '',
	'user' => $_SERVER['VISIT_USER'] ?? '',
	'password' => $_SERVER['VISIT_PASSWORD'] ?? '',
	'only_db' => [str_replace('_', '\_', $_SERVER['VISIT_DB'] ?? '-')],
	'verbose' => $_SERVER['VISIT_TITLE'] ?? '',
];
$cfg['ServerDefault'] = 1;
$cfg['blowfish_secret'] = substr($_SERVER['VISIT_SECRET'] ?? '', 0, 32);
$cfg['DefaultLang'] = $_SERVER['VISIT_LANG'] ?? 'en';
$cfg['TempDir'] = '/tmp/phpmyadmin';
$cfg['LoginCookieValidity'] = 43200;
$cfg['VersionCheck'] = false;
$cfg['SendErrorReports'] = 'never';
$cfg['PmaNoRelation_DisableWarning'] = true;
$cfg['ShowCreateDb'] = false;
$cfg['ShowChgPassword'] = false;
$cfg['ShowPhpInfo'] = false;
$cfg['AllowUserDropDatabase'] = false;
$cfg['UploadDir'] = '';
$cfg['SaveDir'] = '';

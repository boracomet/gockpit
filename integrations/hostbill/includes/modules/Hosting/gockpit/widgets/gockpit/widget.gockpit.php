<?php

/** One click from the client area into the panel. The link is made on the click: it works once, for two minutes. */
class widget_gockpit extends HostingWidget
{
    protected $description = 'Opens the panel without asking for the password again';
    protected $widgetfullname = 'Open the panel';

    public function clientFunction(&$module)
    {
        $open = $_POST['gockpit_open'] ?? '';
        if ($_SERVER['REQUEST_METHOD'] === 'POST' && in_array($open, ['panel', 'app'], true)) {
            $to = $module->signIn($open);
            if ($to !== false) {
                header('Location: ' . $to);
                exit;
            }
        }
        return ['gockpit.tpl', ['gockpit' => $module->look()]];
    }
}

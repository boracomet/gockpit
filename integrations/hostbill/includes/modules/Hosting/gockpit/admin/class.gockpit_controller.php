<?php

/** The page of the staff: how the account stands, and one click into it. */
class gockpit_controller extends HBController
{
    public function accountdetails($params)
    {
        if ($_SERVER['REQUEST_METHOD'] === 'POST' && in_array($_POST['gockpit_open'] ?? '', ['panel', 'app'], true)) {
            $to = $this->module->signIn($_POST['gockpit_open']);
            if ($to !== false) {
                header('Location: ' . $to);
                exit;
            }
        }
        $this->template->assign('gockpit', $this->module->look());
        $this->template->assign('custom_template', APPDIR_MODULES . 'Hosting/gockpit/templates/admin.tpl');
    }
}

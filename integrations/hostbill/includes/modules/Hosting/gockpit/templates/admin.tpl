{if $gockpit}
<p>{$gockpit.login|escape}{if $gockpit.site} · <a href="{$gockpit.site|escape}" target="_blank" rel="noopener">{$gockpit.site|escape}</a>{/if}</p>
<form method="post" action="" target="_blank"><button class="btn btn-primary" name="gockpit_open" value="panel">Open the panel</button>
{if $gockpit.app_enter}<button class="btn" name="gockpit_open" value="app">{$gockpit.app_title|escape}</button>{/if}{securitytoken}</form>
{else}<p>The panel does not answer right now.</p>{/if}

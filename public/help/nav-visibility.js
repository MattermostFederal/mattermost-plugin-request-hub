/* Hide Configure for non-System Admins and AI agents when Offer tools to Agents is off.
   Reads /api/v1/config (same-origin session). Fail-open if the call fails. */
(function () {
    var parts = location.pathname.split('/');
    var pluginIdx = parts.indexOf('plugins');
    if (pluginIdx < 0 || !parts[pluginIdx + 1]) {
        return;
    }
    var pluginId = parts[pluginIdx + 1];
    var page = parts[parts.length - 1] || '';
    // Site URL subpath: /mattermost/plugins/<id>/... → prefix /mattermost
    var sitePrefix = pluginIdx > 0 ? parts.slice(0, pluginIdx).join('/') : '';

    function hide(selector) {
        document.querySelectorAll(selector).forEach(function (el) {
            el.hidden = true;
            el.style.display = 'none';
        });
    }

    fetch(sitePrefix + '/plugins/' + encodeURIComponent(pluginId) + '/api/v1/config', {
        method: 'GET',
        credentials: 'same-origin',
        headers: {'X-Requested-With': 'XMLHttpRequest'},
    })
        .then(function (res) {
            return res.ok ? res.json() : null;
        })
        .then(function (cfg) {
            if (!cfg) {
                return;
            }
            // Omit is_system_admin when GetUser fails — treat as unknown and
            // keep Configure visible (fail-open). Only hide on confirmed false.
            if (Object.prototype.hasOwnProperty.call(cfg, 'is_system_admin') && !cfg.is_system_admin) {
                hide('a[data-nav="configure"]');
                if (page === 'admin.html') {
                    location.replace('docs.html');
                }
            }
            if (!cfg.enable_mcp) {
                hide('a[data-nav="agents"]');
                hide('[data-nav-agents-ref]');
                if (page === 'agents.html') {
                    location.replace('docs.html');
                }
            }
        })
        .catch(function () {});
})();

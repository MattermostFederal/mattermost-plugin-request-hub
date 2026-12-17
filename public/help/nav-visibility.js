/* Hide Configure for non-System Admins, AI agents when Offer tools to Agents
   is off, and request-type docs when that type is disabled in System Console.
   Reads /api/v1/config (same-origin session). Fail-open if the call fails. */
(function () {
    var parts = location.pathname.split('/');
    // Prefer .../plugins/<id>/public/help/<page> over an earlier site subpath
    // also named "plugins" (e.g. /plugins/plugins/<id>/public/help/...).
    var helpIdx = -1;
    for (var i = parts.length - 1; i >= 1; i--) {
        if (parts[i] === 'help' && parts[i - 1] === 'public') {
            helpIdx = i;
            break;
        }
    }
    if (helpIdx < 3 || parts[helpIdx - 3] !== 'plugins' || !parts[helpIdx - 2]) {
        return;
    }
    var pluginIdx = helpIdx - 3;
    var pluginId = parts[pluginIdx + 1];
    var page = parts[parts.length - 1] || '';
    var sitePrefix = pluginIdx > 0 ? parts.slice(0, pluginIdx).join('/') : '';

    // Help page → config flag(s). Team page covers create-team and Team Admin.
    var pageGates = {
        'channel.html': ['channel'],
        'channel-admin.html': ['channel_admin'],
        'team.html': ['team', 'team_admin'],
        'team-member.html': ['team_member'],
        'team-guest.html': ['team_guest'],
        'bot.html': ['bot'],
        'webhook.html': ['webhook'],
        'user-group.html': ['user_group'],
        'agents.html': ['enable_mcp'],
    };

    function hide(selector) {
        document.querySelectorAll(selector).forEach(function (el) {
            el.hidden = true;
            el.style.display = 'none';
        });
    }

    // Sidebar links disappear; inline prose links become plain text so the
    // surrounding sentence still reads (e.g. "standalone webhooks" stays).
    function hideOrUnwrapLinks(selector) {
        document.querySelectorAll(selector).forEach(function (el) {
            if (el.closest('aside.sidebar nav')) {
                el.hidden = true;
                el.style.display = 'none';
                return;
            }
            if (el.tagName === 'A' && el.parentNode) {
                el.parentNode.replaceChild(document.createTextNode(el.textContent || ''), el);
                return;
            }
            el.hidden = true;
            el.style.display = 'none';
        });
    }

    function enabled(cfg, key) {
        if (key === 'enable_mcp') {
            return !!cfg.enable_mcp;
        }
        return !!cfg[key];
    }

    function anyEnabled(cfg, keys) {
        for (var i = 0; i < keys.length; i++) {
            if (enabled(cfg, keys[i])) {
                return true;
            }
        }
        return false;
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
            // Omit is_system_admin when GetUser fails: treat as unknown and
            // keep Configure visible (fail-open). Only hide on confirmed false.
            if (Object.prototype.hasOwnProperty.call(cfg, 'is_system_admin') && !cfg.is_system_admin) {
                hide('a[data-nav="configure"]');
                if (page === 'admin.html') {
                    location.replace('docs.html');
                }
            }
            if (!cfg.enable_mcp) {
                // Hide the whole "(see AI agents)" wrapper first, then any
                // remaining Agents nav / orphan links.
                hide('[data-nav-agents-ref]');
                hideOrUnwrapLinks('a[data-nav="agents"]');
            }

            var typeKeys = [
                'channel', 'channel_admin', 'team', 'team_admin',
                'team_member', 'team_guest', 'bot', 'webhook', 'user_group',
            ];
            typeKeys.forEach(function (key) {
                if (!enabled(cfg, key)) {
                    // Shared Teams nav (data-nav="team") also covers Team Admin
                    // docs; keep it when team_admin is still on.
                    if (!(key === 'team' && enabled(cfg, 'team_admin'))) {
                        hideOrUnwrapLinks('a[data-nav="' + key + '"]');
                    }
                    hide('[data-nav-type="' + key + '"]');
                }
            });
            // Teams nav link stays if either team or team_admin is on.
            if (!anyEnabled(cfg, ['team', 'team_admin'])) {
                hideOrUnwrapLinks('a[data-nav="team"]');
            }

            var gates = pageGates[page];
            if (gates && !anyEnabled(cfg, gates)) {
                location.replace('docs.html');
            }
        })
        .catch(function () {});
})();

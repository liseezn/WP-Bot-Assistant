(function () {
  if (!window.React || !window.ReactDOM) {
    document.getElementById('root').innerHTML = '<div class="boot">页面依赖加载失败。<br><span style="font-size:11px">本页通过 jsDelivr 加载 React / Babel / Lucide，请确认服务器能访问外网，<br>或把这些文件下载到本地后改为相对路径引用。</span></div>';
    return;
  }
  var useState = React.useState;
  var useEffect = React.useEffect;
  var useMemo = React.useMemo;
  var useRef = React.useRef;
  var useCallback = React.useCallback;
  function cx() {
    var out = [];
    for (var i = 0; i < arguments.length; i++) if (arguments[i]) out.push(arguments[i]);
    return out.join(' ');
  }

  /* ================= API ================= */
  var CSRF = '';
  async function api(path, body, method) {
    var res = await fetch(path, {
      method: method || (body ? 'POST' : 'GET'),
      headers: Object.assign({
        'Content-Type': 'application/json'
      }, CSRF ? {
        'X-CSRF-Token': CSRF
      } : {}),
      body: body ? JSON.stringify(body) : undefined
    });
    var payload = await res.json().catch(function () {
      return {};
    });
    if (!res.ok) {
      var err = payload && payload.error;
      throw new Error(err ? err.code + '：' + err.message : 'HTTP ' + res.status);
    }
    return payload;
  }
  var GET = {
    session: function () {
      return api('/admin/api/session');
    },
    ilink: function () {
      return api('/admin/api/ilink/status');
    },
    sites: function () {
      return api('/admin/api/sites');
    },
    settings: function () {
      return api('/admin/api/settings');
    },
    tasks: function () {
      return api('/admin/api/tasks');
    },
    users: function () {
      return api('/admin/api/users');
    },
    principals: function () {
      return api('/admin/api/principals');
    },
    audit: function () {
      return api('/admin/api/audit');
    },
    logs: function () {
      return api('/admin/api/logs');
    },
    timings: function () {
      return api('/admin/api/timings');
    },
    system: function () {
      return api('/admin/api/system');
    }
  };

  /* ================= 图标 ================= */
  var ICONS = window.lucide && window.lucide.icons || {};
  // Lucide 图标数据结构：[tag, attrs, children[[tag, attrs], ...]]
  var FALLBACK_NODE = ['svg', {}, [['circle', {
    cx: '12',
    cy: '12',
    r: '9'
  }]]];
  function iconChildren(node) {
    var kids = node && node[2] || [];
    var out = [];
    for (var i = 0; i < kids.length; i++) {
      var child = kids[i];
      if (!Array.isArray(child) || typeof child[0] !== 'string') continue;
      out.push(React.createElement(child[0], Object.assign({
        key: i
      }, child[1] || {})));
    }
    return out;
  }
  function formatDuration(seconds) {
    var total = Math.max(0, Math.floor(Number(seconds) || 0));
    var days = Math.floor(total / 86400);
    var hours = Math.floor(total % 86400 / 3600);
    var minutes = Math.floor(total % 3600 / 60);
    if (days > 0) return days + ' 天 ' + hours + ' 小时';
    if (hours > 0) return hours + ' 小时 ' + minutes + ' 分';
    if (minutes > 0) return minutes + ' 分';
    return total + ' 秒';
  }
  function Icon(props) {
    var node = ICONS[props.name] || ICONS.Circle || FALLBACK_NODE;
    var children = iconChildren(node);
    return React.createElement('svg', {
      className: cx('ico', props.className),
      width: props.size || 15,
      height: props.size || 15,
      viewBox: '0 0 24 24',
      fill: 'none',
      stroke: 'currentColor',
      strokeWidth: props.weight || 1.8,
      strokeLinecap: 'round',
      strokeLinejoin: 'round',
      'aria-hidden': 'true'
    }, children);
  }

  /* ================= 通用组件 ================= */
  function Badge(props) {
    var MAP = {
      active: 'ok',
      enabled: 'ok',
      success: 'ok',
      running: 'ok',
      ok: 'ok',
      pending: 'warn',
      queued: 'warn',
      processing: 'warn',
      needs_reconciliation: 'warn',
      cancelled: 'warn',
      warn: 'warn',
      failed: 'bad',
      error: 'bad',
      expired: 'bad',
      revoked: 'bad',
      bad: 'bad',
      disabled: 'dim',
      unknown: 'dim'
    };
    var key = MAP[String(props.status || '').toLowerCase()] || 'dim';
    return /*#__PURE__*/React.createElement("span", {
      className: 'badge badge-' + key
    }, props.children || props.status);
  }
  function StatusDot(props) {
    return /*#__PURE__*/React.createElement("span", {
      className: 'dot ' + (props.tone || 'off')
    });
  }
  function Empty(props) {
    return /*#__PURE__*/React.createElement("div", {
      className: "empty"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: props.icon || 'Inbox',
      size: 22
    }), /*#__PURE__*/React.createElement("p", null, props.text || '暂无数据'), props.action);
  }
  function Skeleton(props) {
    var rows = [];
    for (var i = 0; i < (props.rows || 4); i++) {
      rows.push(/*#__PURE__*/React.createElement("div", {
        key: i,
        className: "sk",
        style: {
          height: 14,
          marginBottom: 10,
          width: 100 - i * 7 + '%'
        }
      }));
    }
    return /*#__PURE__*/React.createElement("div", {
      style: {
        padding: '14px 2px'
      }
    }, rows);
  }
  function Modal(props) {
    useEffect(function () {
      function onKey(e) {
        if (e.key === 'Escape' && props.onClose) props.onClose();
      }
      document.addEventListener('keydown', onKey);
      return function () {
        document.removeEventListener('keydown', onKey);
      };
    }, []);
    return /*#__PURE__*/React.createElement("div", {
      className: "overlay",
      onMouseDown: function (e) {
        if (e.target === e.currentTarget && props.onClose) props.onClose();
      }
    }, /*#__PURE__*/React.createElement("div", {
      className: "modal",
      role: "dialog",
      "aria-modal": "true"
    }, /*#__PURE__*/React.createElement("div", {
      className: "modal-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: props.icon || 'Info',
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, props.title), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      onClick: props.onClose,
      title: "\u5173\u95ED"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "X",
      size: 14
    }))), /*#__PURE__*/React.createElement("div", {
      className: "modal-body"
    }, props.children), props.footer ? /*#__PURE__*/React.createElement("div", {
      className: "modal-foot"
    }, props.footer) : null));
  }
  function useResource(loader, deps) {
    var [state, setState] = useState({
      loading: true,
      data: null,
      error: null
    });
    var ref = useRef(loader);
    ref.current = loader;
    var reload = useCallback(async function () {
      setState(function (s) {
        return {
          loading: true,
          data: s.data,
          error: null
        };
      });
      try {
        var data = await ref.current();
        setState({
          loading: false,
          data: data,
          error: null
        });
      } catch (e) {
        setState({
          loading: false,
          data: null,
          error: e.message
        });
      }
    }, []);
    useEffect(function () {
      reload();
    }, (deps || []).concat([reload]));
    return {
      loading: state.loading,
      data: state.data,
      error: state.error,
      reload: reload
    };
  }

  /* ================= 导航 ================= */
  var NAV = [{
    group: '总览',
    items: [{
      id: 'overview',
      label: '总览',
      icon: 'LayoutDashboard'
    }]
  }, {
    group: '连接',
    items: [{
      id: 'ilink',
      label: '微信连接',
      icon: 'QrCode'
    }, {
      id: 'sites',
      label: 'WordPress 站点',
      icon: 'Globe'
    }, {
      id: 'pairing',
      label: '站点配对',
      icon: 'PlugZap'
    }, {
      id: 'binding',
      label: '微信绑定',
      icon: 'KeyRound'
    }]
  }, {
    group: '用户与权限',
    items: [{
      id: 'users',
      label: '用户',
      icon: 'Users'
    }, {
      id: 'principals',
      label: '微信身份',
      icon: 'Fingerprint'
    }, {
      id: 'audit',
      label: '审计日志',
      icon: 'ScrollText'
    }]
  }, {
    group: '运行',
    items: [{
      id: 'tasks',
      label: '任务记录',
      icon: 'ListChecks'
    }, {
      id: 'diagnostics',
      label: '日志与诊断',
      icon: 'Activity'
    }]
  }, {
    group: '系统',
    items: [{
      id: 'system',
      label: '系统信息',
      icon: 'Info'
    }, {
      id: 'settings',
      label: '系统设置',
      icon: 'Sliders'
    }]
  }];
  var PAGE_META = {
    overview: {
      title: '总览',
      crumb: '控制台',
      desc: '通道、站点与任务的实时状态'
    },
    ilink: {
      title: '微信连接',
      crumb: '连接',
      desc: '扫码登录、启停微信通道；凭据保存在 /data/ilink/token.json（0600）'
    },
    sites: {
      title: 'WordPress 站点',
      crumb: '连接',
      desc: '管理接入 Relay 的 WordPress 站点，检查连通性与插件版本'
    },
    pairing: {
      title: '站点配对',
      crumb: '连接',
      desc: '一次性配对字符串，10 分钟内有效、用完即焚'
    },
    binding: {
      title: '微信绑定',
      crumb: '连接',
      desc: '为管理员账号绑定微信身份，绑定码 10 分钟有效'
    },
    users: {
      title: '用户',
      crumb: '用户与权限',
      desc: 'Relay 账号列表'
    },
    principals: {
      title: '微信身份',
      crumb: '用户与权限',
      desc: '已绑定的微信外部身份，可随时解绑'
    },
    audit: {
      title: '审计日志',
      crumb: '用户与权限',
      desc: '最近的管理与业务操作记录'
    },
    tasks: {
      title: '任务记录',
      crumb: '运行',
      desc: '异步任务执行情况，失败任务可重新入队'
    },
    diagnostics: {
      title: '日志与诊断',
      crumb: '运行',
      desc: '运行日志与消息耗时并排查看，定位模型或 WordPress 调用瓶颈'
    },
    system: {
      title: '系统信息',
      crumb: '系统',
      desc: 'Relay / Go / 数据库版本、运行时长、站点与 AI 概要'
    },
    settings: {
      title: '系统设置',
      crumb: '系统',
      desc: '保存后新请求立即生效；监听地址、密钥等系统项仍需重启'
    }
  };

  /* ================= 登录 ================= */
  function LoginView(props) {
    var [username, setUsername] = useState('');
    var [password, setPassword] = useState('');
    var [busy, setBusy] = useState(false);
    var [msg, setMsg] = useState('');
    async function submit(e) {
      if (e) e.preventDefault();
      setBusy(true);
      setMsg('');
      try {
        var payload = await api('/admin/api/login', {
          username: username.trim(),
          password: password
        });
        setPassword('');
        props.onLogin(payload);
      } catch (err) {
        setMsg(err.message);
      }
      setBusy(false);
    }
    return /*#__PURE__*/React.createElement("div", {
      className: "login"
    }, /*#__PURE__*/React.createElement("form", {
      className: "login-card card",
      onSubmit: submit
    }, /*#__PURE__*/React.createElement("div", {
      className: "brand"
    }, /*#__PURE__*/React.createElement("span", {
      className: "mark"
    }, "W"), /*#__PURE__*/React.createElement("span", null, /*#__PURE__*/React.createElement("b", null, "WP Bot Assistant"), /*#__PURE__*/React.createElement("span", null, "Relay Console"))), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u7528\u6237\u540D"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      autoComplete: "username",
      value: username,
      placeholder: "\u7AD9\u957F",
      onChange: function (e) {
        setUsername(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u53E3\u4EE4"), /*#__PURE__*/React.createElement("input", {
      type: "password",
      autoComplete: "current-password",
      value: password,
      placeholder: "\u81F3\u5C11 12 \u4F4D",
      onChange: function (e) {
        setPassword(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-primary",
      style: {
        width: '100%',
        height: 34
      },
      disabled: busy || !username || !password
    }, /*#__PURE__*/React.createElement(Icon, {
      name: busy ? 'Loader' : 'LogIn',
      size: 14
    }), busy ? '正在登录…' : '登录'), msg ? /*#__PURE__*/React.createElement("div", {
      className: "login-err"
    }, msg) : null, props.notice ? /*#__PURE__*/React.createElement("div", {
      className: "login-err"
    }, props.notice) : null, props.hasCredential === false ? /*#__PURE__*/React.createElement("div", {
      className: "login-foot"
    }, "\u5C1A\u672A\u8BBE\u7F6E\u7BA1\u7406\u53E3\u4EE4\uFF1A\u8BF7\u5148\u8FD0\u884C\u5B89\u88C5\u5411\u5BFC\uFF0C\u6216\u6267\u884C", /*#__PURE__*/React.createElement("br", null), /*#__PURE__*/React.createElement("code", null, "wpbot-relay admin set-password --user-id 1")) : /*#__PURE__*/React.createElement("div", {
      className: "login-foot"
    }, "\u7BA1\u7406\u53F0\u4EC5\u5EFA\u8BAE\u5728\u672C\u673A / \u5185\u7F51\u8BBF\u95EE\uFF0C\u6216\u7F6E\u4E8E HTTPS \u53CD\u5411\u4EE3\u7406\u4E4B\u540E\u3002")));
  }

  /* ================= 总览 ================= */
  function OverviewPage(props) {
    var ilink = useResource(GET.ilink, []);
    var sites = useResource(GET.sites, []);
    var tasks = useResource(GET.tasks, []);
    var users = useResource(GET.users, []);
    var logs = useResource(GET.logs, []);
    var settings = useResource(GET.settings, []);
    var siteList = sites.data && sites.data.sites || [];
    var taskList = tasks.data && tasks.data.tasks || [];
    var userList = users.data && users.data.users || [];
    var logList = logs.data && logs.data.logs || [];
    var s = ilink.data || {};
    var activeSites = siteList.filter(function (x) {
      return x.status === 'active';
    }).length;
    var failedTasks = taskList.filter(function (x) {
      return ['failed', 'cancelled', 'needs_reconciliation'].indexOf(x.status) >= 0;
    });
    var alarms = logList.filter(function (x) {
      return x.level === 'ERROR' || x.level === 'WARN';
    }).slice(0, 6);
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "grid c4",
      style: {
        marginBottom: 14
      }
    }, /*#__PURE__*/React.createElement("div", {
      className: 'stat' + (s.running ? '' : ' warn')
    }, /*#__PURE__*/React.createElement("div", {
      className: "lab"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Radio",
      size: 12
    }), " \u5FAE\u4FE1\u901A\u9053"), /*#__PURE__*/React.createElement("div", {
      className: "val"
    }, ilink.loading ? '—' : s.running ? '运行中' : '已停止'), /*#__PURE__*/React.createElement("div", {
      className: "sub"
    }, s.credential_exists ? '凭据已保存' : '尚未扫码登录')), /*#__PURE__*/React.createElement("div", {
      className: 'stat' + ((settings.data && settings.data.values && settings.data.values['ai.enabled']) === 'true' || (settings.data && settings.data.values && settings.data.values['ai.enabled']) === true ? '' : ' warn')
    }, /*#__PURE__*/React.createElement("div", {
      className: "lab"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Sparkles",
      size: 12
    }), " AI"), /*#__PURE__*/React.createElement("div", {
      className: "val"
    }, settings.loading ? '—' : (settings.data && settings.data.values || {})['ai.enabled'] === 'true' || (settings.data && settings.data.values || {})['ai.enabled'] === true ? '已启用' : '未启用'), /*#__PURE__*/React.createElement("div", {
      className: "sub"
    }, String((settings.data && settings.data.values || {})['ai.model'] || '未配置模型').slice(0, 28))), /*#__PURE__*/React.createElement("div", {
      className: "stat"
    }, /*#__PURE__*/React.createElement("div", {
      className: "lab"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Globe",
      size: 12
    }), " \u7AD9\u70B9"), /*#__PURE__*/React.createElement("div", {
      className: "val"
    }, sites.loading ? '—' : siteList.length), /*#__PURE__*/React.createElement("div", {
      className: "sub"
    }, activeSites, " \u4E2A\u542F\u7528\u4E2D")), /*#__PURE__*/React.createElement("div", {
      className: 'stat' + (failedTasks.length ? ' bad' : '')
    }, /*#__PURE__*/React.createElement("div", {
      className: "lab"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "ListChecks",
      size: 12
    }), " \u5F85\u5904\u7406\u4EFB\u52A1"), /*#__PURE__*/React.createElement("div", {
      className: "val"
    }, tasks.loading ? '—' : failedTasks.length), /*#__PURE__*/React.createElement("div", {
      className: "sub"
    }, "\u5171 ", taskList.length, " \u6761\u8BB0\u5F55")), /*#__PURE__*/React.createElement("div", {
      className: "stat"
    }, /*#__PURE__*/React.createElement("div", {
      className: "lab"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Users",
      size: 12
    }), " \u7528\u6237"), /*#__PURE__*/React.createElement("div", {
      className: "val"
    }, users.loading ? '—' : userList.length), /*#__PURE__*/React.createElement("div", {
      className: "sub"
    }, props.session.user ? props.session.user.name : '-'))), /*#__PURE__*/React.createElement("div", {
      className: "grid split"
    }, /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Radio",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u901A\u9053\u72B6\u6001"), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-ghost",
      onClick: function () {
        props.navigate('ilink');
      }
    }, "\u7BA1\u7406 ", /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    }))), ilink.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), ilink.error) : /*#__PURE__*/React.createElement("div", {
      className: "status-strip"
    }, /*#__PURE__*/React.createElement(StatusDot, {
      tone: s.running ? 'on' : 'off'
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, "\u901A\u9053 ", /*#__PURE__*/React.createElement("b", null, s.running ? '运行中' : '已停止')), /*#__PURE__*/React.createElement("span", {
      className: "sep"
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, "\u51ED\u636E ", /*#__PURE__*/React.createElement("b", null, s.credential_exists ? '已保存' : '未登录')), /*#__PURE__*/React.createElement("span", {
      className: "sep"
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, s.credential_expired ? /*#__PURE__*/React.createElement(Badge, {
      status: "expired"
    }, "\u4F1A\u8BDD\u8FC7\u671F") : /*#__PURE__*/React.createElement(Badge, {
      status: "active"
    }, "\u6709\u6548"))), s.credential_expired ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad",
      style: {
        marginTop: 12
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, /*#__PURE__*/React.createElement("b", null, "\u4F1A\u8BDD\u5DF2\u8FC7\u671F\uFF0C\u9700\u8981\u91CD\u65B0\u626B\u7801\u3002"), "\u5148\u83B7\u53D6\u767B\u5F55\u4E8C\u7EF4\u7801\u5B8C\u6210\u626B\u7801\uFF0C\u518D\u542F\u52A8\u901A\u9053\uFF1B\u91CD\u626B\u4E4B\u524D\u53CD\u590D\u70B9\u300C\u542F\u52A8\u901A\u9053\u300D\u53EA\u4F1A\u6301\u7EED\u5931\u8D25\u3002")) : null, s.last_error ? /*#__PURE__*/React.createElement("div", {
      className: "mono",
      style: {
        marginTop: 10,
        color: '#a08a86'
      }
    }, "\u6700\u8FD1\u9519\u8BEF\uFF1A", s.last_error) : null), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "ListChecks",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u5931\u8D25\u4EFB\u52A1"), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-ghost",
      onClick: function () {
        props.navigate('tasks');
      }
    }, "\u5168\u90E8 ", /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    }))), tasks.loading ? /*#__PURE__*/React.createElement(Skeleton, {
      rows: 3
    }) : failedTasks.length === 0 ? /*#__PURE__*/React.createElement(Empty, {
      icon: "CheckCircle2",
      text: "\u6CA1\u6709\u5F85\u5904\u7406\u7684\u5931\u8D25\u4EFB\u52A1"
    }) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", null, "ID"), /*#__PURE__*/React.createElement("th", null, "\u7AD9\u70B9"), /*#__PURE__*/React.createElement("th", null, "\u52A8\u4F5C"), /*#__PURE__*/React.createElement("th", null, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", null, "\u9519\u8BEF\u7801"), /*#__PURE__*/React.createElement("th", {
      style: {
        textAlign: 'right'
      }
    }, "\u64CD\u4F5C"))), /*#__PURE__*/React.createElement("tbody", null, failedTasks.slice(0, 5).map(function (t) {
      var needsReconcile = t.status === 'needs_reconciliation';
      return /*#__PURE__*/React.createElement("tr", {
        key: t.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, "#", t.id), /*#__PURE__*/React.createElement("td", null, t.site_id), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.action), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: t.status
      })), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.last_error_code || '-'), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("div", {
        className: "cell-actions"
      }, needsReconcile ? /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          props.reconcileTask(t.id);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "SearchCheck",
        size: 13
      }), " \u6838\u5BF9") : /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          props.retryTask(t.id);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "RotateCw",
        size: 13
      }), " \u91CD\u8BD5"))));
    })))))), /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u6700\u8FD1\u544A\u8B66"), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-ghost",
      onClick: function () {
        props.navigate('diagnostics');
      }
    }, "\u65E5\u5FD7 ", /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    }))), logs.loading ? /*#__PURE__*/React.createElement(Skeleton, {
      rows: 4
    }) : alarms.length === 0 ? /*#__PURE__*/React.createElement(Empty, {
      icon: "ShieldCheck",
      text: "\u8FD1\u671F\u6CA1\u6709 WARN / ERROR \u65E5\u5FD7"
    }) : /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'grid',
        gap: 10
      }
    }, alarms.map(function (item, i) {
      return /*#__PURE__*/React.createElement("div", {
        key: i,
        style: {
          display: 'flex',
          gap: 9,
          alignItems: 'baseline'
        }
      }, /*#__PURE__*/React.createElement("span", {
        className: 'lvl lvl-' + item.level,
        style: {
          flex: 'none',
          width: 42
        }
      }, item.level), /*#__PURE__*/React.createElement("span", {
        className: "mono",
        style: {
          flex: 1,
          color: 'var(--text-2)',
          fontFamily: 'var(--mono)',
          fontSize: 11,
          wordBreak: 'break-word'
        }
      }, item.message, /*#__PURE__*/React.createElement("span", {
        style: {
          display: 'block',
          color: '#666560',
          fontSize: 10.5
        }
      }, item.ts)));
    }))), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Zap",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u5FEB\u6377\u64CD\u4F5C")), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'grid',
        gap: 8
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn",
      style: {
        justifyContent: 'space-between'
      },
      onClick: function () {
        props.navigate('pairing');
      }
    }, /*#__PURE__*/React.createElement("span", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 7
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "PlugZap",
      size: 13
    }), " \u751F\u6210 WordPress \u914D\u5BF9\u5B57\u7B26\u4E32"), /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      style: {
        justifyContent: 'space-between'
      },
      onClick: function () {
        props.navigate('binding');
      }
    }, /*#__PURE__*/React.createElement("span", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 7
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "KeyRound",
      size: 13
    }), " \u751F\u6210\u5FAE\u4FE1\u7ED1\u5B9A\u7801"), /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      style: {
        justifyContent: 'space-between'
      },
      onClick: function () {
        props.navigate('ilink');
      }
    }, /*#__PURE__*/React.createElement("span", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 7
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "QrCode",
      size: 13
    }), " \u626B\u7801\u767B\u5F55\u5FAE\u4FE1\u901A\u9053"), /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      style: {
        justifyContent: 'space-between'
      },
      onClick: function () {
        props.navigate('settings');
      }
    }, /*#__PURE__*/React.createElement("span", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 7
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Sliders",
      size: 13
    }), " \u4FEE\u6539\u8FD0\u884C\u914D\u7F6E"), /*#__PURE__*/React.createElement(Icon, {
      name: "ChevronRight",
      size: 13
    })))))));
  }

  /* ================= iLink ================= */
  function IlinkPage(props) {
    var res = useResource(GET.ilink, []);
    var [qr, setQr] = useState(null);
    var [qrStatus, setQrStatus] = useState('');
    var [busy, setBusy] = useState('');
    var pollRef = useRef(null);
    useEffect(function () {
      return function () {
        if (pollRef.current) clearTimeout(pollRef.current);
      };
    }, []);
    var s = res.data || {};
    async function run(name, fn) {
      setBusy(name);
      try {
        await fn();
      } catch (e) {
        props.notify(e.message, 'bad');
      }
      setBusy('');
    }
    function startChannel() {
      run('start', async function () {
        await api('/admin/api/ilink/start', {});
        props.notify('通道已启动');
        res.reload();
      });
    }
    function stopChannel() {
      run('stop', async function () {
        await api('/admin/api/ilink/stop', {});
        props.notify('通道已停止（凭据仍保留）');
        res.reload();
      });
    }
    function poll(sessionId) {
      pollRef.current = setTimeout(async function () {
        try {
          var st = await api('/admin/api/ilink/login/' + encodeURIComponent(sessionId));
          setQrStatus(st.message || st.status);
          if (st.status === 'succeeded') {
            props.notify('扫码成功，凭据已保存；点「启动通道」开始收发');
            res.reload();
            setQrStatus('登录成功，凭据已保存');
            return;
          }
          if (st.status === 'failed') {
            props.notify('iLink 登录失败：' + (st.message || ''), 'bad');
            res.reload();
            return;
          }
          poll(sessionId);
        } catch (e) {
          setQrStatus('查询状态失败：' + e.message);
        }
      }, 2000);
    }
    function startLogin() {
      run('login', async function () {
        var payload = await api('/admin/api/ilink/login', {});
        if (!payload.session_id) {
          props.notify('未获取到二维码：' + (payload.status || ''), 'bad');
          return;
        }
        setQr({
          sessionId: payload.session_id,
          scanUrl: payload.scan_url || ''
        });
        setQrStatus('等待扫码…');
        poll(payload.session_id);
      });
    }
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "grid split"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Radio",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u901A\u9053\u72B6\u6001"), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u5237\u65B0",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }))), res.loading && !res.data ? /*#__PURE__*/React.createElement(Skeleton, {
      rows: 2
    }) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "status-strip"
    }, /*#__PURE__*/React.createElement(StatusDot, {
      tone: s.running ? 'on' : 'off'
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, "\u901A\u9053 ", /*#__PURE__*/React.createElement("b", null, s.running ? '运行中' : '已停止')), /*#__PURE__*/React.createElement("span", {
      className: "sep"
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, "\u51ED\u636E ", /*#__PURE__*/React.createElement("b", null, s.credential_exists ? '已保存' : '未登录')), /*#__PURE__*/React.createElement("span", {
      className: "sep"
    }), /*#__PURE__*/React.createElement("span", {
      className: "kv"
    }, s.credential_expired ? /*#__PURE__*/React.createElement(Badge, {
      status: "expired"
    }, "\u4F1A\u8BDD\u8FC7\u671F") : /*#__PURE__*/React.createElement(Badge, {
      status: "active"
    }, "\u53EF\u7528"))), s.credential_expired ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad",
      style: {
        marginTop: 12
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, /*#__PURE__*/React.createElement("b", null, "\u4F1A\u8BDD\u5DF2\u8FC7\u671F\uFF0C\u9700\u8981\u91CD\u65B0\u626B\u7801\u3002"), "\u70B9\u300C\u83B7\u53D6\u767B\u5F55\u4E8C\u7EF4\u7801\u300D\u91CD\u65B0\u626B\u7801\u540E\u518D\u542F\u52A8\u901A\u9053\u3002")) : null, s.last_error ? /*#__PURE__*/React.createElement("div", {
      className: "mono",
      style: {
        marginTop: 10
      }
    }, "\u6700\u8FD1\u9519\u8BEF\uFF1A", s.last_error) : null, /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        gap: 8,
        marginTop: 14,
        flexWrap: 'wrap'
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn btn-primary",
      onClick: startChannel,
      disabled: busy === 'start'
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Play",
      size: 13
    }), " \u542F\u52A8\u901A\u9053"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: stopChannel,
      disabled: busy === 'stop'
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Square",
      size: 12
    }), " \u505C\u6B62\u901A\u9053"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: startLogin,
      disabled: busy === 'login'
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "QrCode",
      size: 13
    }), " \u83B7\u53D6\u767B\u5F55\u4E8C\u7EF4\u7801")), /*#__PURE__*/React.createElement("div", {
      className: "card-note",
      style: {
        marginTop: 12,
        marginBottom: 0
      }
    }, "\u626B\u7801\u540E\u70B9\u300C\u542F\u52A8\u901A\u9053\u300D\u5373\u53EF\u6536\u53D1\uFF0C\u65E0\u9700\u91CD\u542F\uFF1B\u8BBE\u7F6E ", /*#__PURE__*/React.createElement("code", null, "ILINK_SDK"), " \u540E\u91CD\u542F\u4F1A\u81EA\u52A8\u542F\u52A8\u901A\u9053\u3002"))), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "QrCode",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u626B\u7801\u767B\u5F55")), !qr ? /*#__PURE__*/React.createElement(Empty, {
      icon: "ScanLine",
      text: "\u5C1A\u672A\u53D1\u8D77\u767B\u5F55\uFF0C\u70B9\u5DE6\u4FA7\u300C\u83B7\u53D6\u767B\u5F55\u4E8C\u7EF4\u7801\u300D"
    }) : /*#__PURE__*/React.createElement("div", {
      className: "qr-wrap"
    }, /*#__PURE__*/React.createElement("div", {
      className: "qr-box"
    }, /*#__PURE__*/React.createElement("img", {
      src: '/admin/api/ilink/qr/' + encodeURIComponent(qr.sessionId),
      alt: "iLink \u767B\u5F55\u4E8C\u7EF4\u7801"
    })), /*#__PURE__*/React.createElement("div", {
      className: "qr-meta"
    }, /*#__PURE__*/React.createElement("div", {
      style: {
        color: 'var(--text-2)'
      }
    }, qrStatus), /*#__PURE__*/React.createElement("div", {
      style: {
        marginTop: 8
      }
    }, "\u7528\u5FAE\u4FE1\u626B\u7801\uFF0C\u5B8C\u6210\u540E\u672C\u9875\u4F1A\u81EA\u52A8\u66F4\u65B0\u72B6\u6001\u3002"), qr.scanUrl ? /*#__PURE__*/React.createElement("div", {
      style: {
        marginTop: 8
      }
    }, /*#__PURE__*/React.createElement("a", {
      href: qr.scanUrl,
      target: "_blank",
      rel: "noreferrer"
    }, "\u4E8C\u7EF4\u7801\u663E\u793A\u5F02\u5E38\uFF1F\u5728\u5FAE\u4FE1\u9875\u9762\u6253\u5F00")) : null)))));
  }

  /* ================= 站点 ================= */
  function SitesPage(props) {
    var res = useResource(GET.sites, []);
    var [keyword, setKeyword] = useState('');
    var [status, setStatus] = useState('all');
    var [editing, setEditing] = useState(null);
    var [removing, setRemoving] = useState(null);
    var [forceHint, setForceHint] = useState(false);
    var [saving, setSaving] = useState(false);
    var list = res.data && res.data.sites || [];
    var filtered = useMemo(function () {
      return list.filter(function (s) {
        if (status !== 'all' && s.status !== status) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(s.name || '').toLowerCase().indexOf(k) >= 0 || String(s.url || '').toLowerCase().indexOf(k) >= 0 || String(s.id).indexOf(k) >= 0 || String(s.note || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, keyword, status]);
    async function doCheck(site) {
      try {
        var payload = await api('/admin/api/sites/' + site.id + '/check', {});
        props.notify('站点 ' + site.id + ' 检查完成：' + payload.site.status + ' / ' + (payload.site.plugin_version || '未识别版本'));
      } catch (e) {
        props.notify('检查失败：' + e.message, 'bad');
      }
      res.reload();
    }
    async function doToggle(site) {
      try {
        await api('/admin/api/sites/' + site.id + '/status', {
          status: site.status === 'disabled' ? 'active' : 'disabled'
        });
        props.notify('站点 ' + site.id + ' 已' + (site.status === 'disabled' ? '启用' : '停用'));
      } catch (e) {
        props.notify('状态更新失败：' + e.message, 'bad');
      }
      res.reload();
    }
    async function saveEdit() {
      if (!editing || !editing.name.trim()) return;
      setSaving(true);
      try {
        await api('/admin/api/sites/' + editing.id, {
          name: editing.name.trim(),
          note: editing.note
        }, 'PATCH');
        props.notify('站点 ' + editing.id + ' 已更新');
        setEditing(null);
        res.reload();
      } catch (e) {
        props.notify('更新失败：' + e.message, 'bad');
      }
      setSaving(false);
    }
    async function confirmRemove(force) {
      if (!removing) return;
      setSaving(true);
      try {
        await api('/admin/api/sites/' + removing.id + (force ? '?force=1' : ''), {}, 'DELETE');
        props.notify('站点 ' + removing.id + ' 已删除');
        setRemoving(null);
        setForceHint(false);
        res.reload();
      } catch (e) {
        if (!force && String(e.message).indexOf('任务或确认记录') >= 0) {
          setForceHint(true);
        } else {
          props.notify('删除失败：' + e.message, 'bad');
        }
      }
      setSaving(false);
    }
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("div", {
      className: "search"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Search",
      size: 13
    }), /*#__PURE__*/React.createElement("input", {
      type: "text",
      placeholder: "\u641C\u7D22\u540D\u79F0 / \u57DF\u540D / \u5907\u6CE8",
      value: keyword,
      onChange: function (e) {
        setKeyword(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("select", {
      style: {
        width: 130
      },
      value: status,
      onChange: function (e) {
        setStatus(e.target.value);
      }
    }, /*#__PURE__*/React.createElement("option", {
      value: "all"
    }, "\u5168\u90E8\u72B6\u6001"), /*#__PURE__*/React.createElement("option", {
      value: "active"
    }, "\u542F\u7528"), /*#__PURE__*/React.createElement("option", {
      value: "disabled"
    }, "\u505C\u7528")), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "count"
    }, filtered.length, " / ", list.length, " \u4E2A\u7AD9\u70B9"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }), " \u5237\u65B0")), res.loading && !res.data ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 5
    })) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : list.length === 0 ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "Globe",
      text: "\u8FD8\u6CA1\u6709\u7AD9\u70B9\uFF1A\u7528\u300CWordPress \u914D\u5BF9\u300D\u6216\u5728 CLI \u4E2D\u6CE8\u518C"
    })) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 54
      }
    }, "ID"), /*#__PURE__*/React.createElement("th", null, "\u540D\u79F0"), /*#__PURE__*/React.createElement("th", null, "URL"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 84
      }
    }, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 96
      }
    }, "\u63D2\u4EF6"), /*#__PURE__*/React.createElement("th", null, "\u5907\u6CE8"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 150
      }
    }, "\u6700\u8FD1\u68C0\u67E5"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 132,
        textAlign: 'right'
      }
    }, "\u64CD\u4F5C"))), /*#__PURE__*/React.createElement("tbody", null, filtered.map(function (s) {
      return /*#__PURE__*/React.createElement("tr", {
        key: s.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, s.id), /*#__PURE__*/React.createElement("td", {
        style: {
          color: 'var(--text)',
          fontWeight: 500
        }
      }, s.name), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          maxWidth: 260,
          overflow: 'hidden',
          textOverflow: 'ellipsis',
          whiteSpace: 'nowrap'
        },
        title: s.url
      }, s.url), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: s.status
      })), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, s.plugin_version || '-'), /*#__PURE__*/React.createElement("td", {
        style: {
          maxWidth: 180,
          overflow: 'hidden',
          textOverflow: 'ellipsis',
          whiteSpace: 'nowrap'
        },
        title: s.note || ''
      }, s.note || '-'), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, s.last_checked_at || '-'), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("div", {
        className: "cell-actions"
      }, /*#__PURE__*/React.createElement("button", {
        className: "icon-btn",
        title: "\u68C0\u67E5\u8FDE\u901A\u6027",
        onClick: function () {
          doCheck(s);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "PlugZap",
        size: 13
      })), /*#__PURE__*/React.createElement("button", {
        className: "icon-btn",
        title: "\u7F16\u8F91",
        onClick: function () {
          setEditing({
            id: s.id,
            name: s.name,
            note: s.note || '',
            url: s.url
          });
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Pencil",
        size: 13
      })), /*#__PURE__*/React.createElement("button", {
        className: "icon-btn",
        title: s.status === 'disabled' ? '启用' : '停用',
        onClick: function () {
          doToggle(s);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Power",
        size: 13
      })), /*#__PURE__*/React.createElement("button", {
        className: "icon-btn danger",
        title: "\u5220\u9664",
        onClick: function () {
          setRemoving(s);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Trash2",
        size: 13
      })))));
    }), filtered.length === 0 ? /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("td", {
      colSpan: "8"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "Search",
      text: "\u6CA1\u6709\u5339\u914D\u7684\u7AD9\u70B9"
    }))) : null))), editing ? /*#__PURE__*/React.createElement(Modal, {
      title: '编辑站点 #' + editing.id,
      icon: "Pencil",
      onClose: function () {
        setEditing(null);
      },
      footer: /*#__PURE__*/React.createElement(React.Fragment, null, /*#__PURE__*/React.createElement("button", {
        className: "btn",
        onClick: function () {
          setEditing(null);
        }
      }, "\u53D6\u6D88"), /*#__PURE__*/React.createElement("button", {
        className: "btn btn-primary",
        onClick: saveEdit,
        disabled: saving || !editing.name.trim()
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Check",
        size: 13
      }), " \u4FDD\u5B58"))
    }, /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u7AD9\u70B9 URL"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: editing.url,
      readOnly: true,
      style: {
        color: 'var(--muted)',
        fontFamily: 'var(--mono)',
        fontSize: 12
      }
    }), /*#__PURE__*/React.createElement("div", {
      className: "help"
    }, "URL \u7531\u914D\u5BF9\u6D41\u7A0B\u5199\u5165\uFF0C\u7BA1\u7406\u53F0\u4E0D\u53EF\u4FEE\u6539\u3002")), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u7AD9\u70B9\u540D\u79F0"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: editing.name,
      autoFocus: true,
      onChange: function (e) {
        setEditing(Object.assign({}, editing, {
          name: e.target.value
        }));
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u5907\u6CE8"), /*#__PURE__*/React.createElement("textarea", {
      rows: "3",
      value: editing.note,
      placeholder: "\u4F8B\u5982\uFF1A\u4E3B\u7AD9 / \u6D4B\u8BD5\u73AF\u5883",
      onChange: function (e) {
        setEditing(Object.assign({}, editing, {
          note: e.target.value
        }));
      }
    }))) : null, removing ? /*#__PURE__*/React.createElement(Modal, {
      title: forceHint ? '强制删除站点' : '删除站点',
      icon: "Trash2",
      onClose: function () {
        setRemoving(null);
        setForceHint(false);
      },
      footer: /*#__PURE__*/React.createElement(React.Fragment, null, /*#__PURE__*/React.createElement("button", {
        className: "btn",
        onClick: function () {
          setRemoving(null);
          setForceHint(false);
        }
      }, "\u53D6\u6D88"), /*#__PURE__*/React.createElement("button", {
        className: "btn btn-danger",
        onClick: function () {
          confirmRemove(forceHint);
        },
        disabled: saving
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Trash2",
        size: 13
      }), " ", forceHint ? '强制删除并清理' : '确认删除'))
    }, forceHint ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, "\u7AD9\u70B9 ", /*#__PURE__*/React.createElement("b", null, removing.name), "\uFF08#", removing.id, "\uFF09\u4ECD\u6709\u4EFB\u52A1\u6216\u786E\u8BA4\u8BB0\u5F55\u3002\u5F3A\u5236\u5220\u9664\u4F1A", /*#__PURE__*/React.createElement("b", null, "\u4E00\u5E76\u6E05\u7406\u8BE5\u7AD9\u70B9\u7684\u4EFB\u52A1\u3001\u786E\u8BA4\u8BB0\u5F55\u4E0E\u4E8B\u4EF6"), "\uFF0C\u4E0D\u53EF\u64A4\u9500\u3002\u9002\u7528\u4E8E\u7AD9\u70B9\u5DF2\u5931\u6548\u3001\u51C6\u5907\u91CD\u65B0\u63A5\u5165\u7684\u573A\u666F\u3002")) : /*#__PURE__*/React.createElement("div", {
      className: "banner banner-warn"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, "\u5C06\u5220\u9664\u7AD9\u70B9 ", /*#__PURE__*/React.createElement("b", null, removing.name), "\uFF08#", removing.id, "\uFF09\u53CA\u5176\u5173\u8054\u51ED\u636E\uFF0C\u6B64\u64CD\u4F5C\u4E0D\u53EF\u64A4\u9500\u3002"))) : null);
  }

  /* ================= 配对 / 绑定 ================= */
  function PairingPage(props) {
    var [busy, setBusy] = useState(false);
    var [code, setCode] = useState('');
    var [expires, setExpires] = useState('');
    async function generate() {
      setBusy(true);
      try {
        var payload = await api('/admin/api/pairing-code', {
          ttl_seconds: 600
        });
        setCode(payload.pairing_string);
        setExpires(payload.expires_at || '');
        props.notify('配对字符串已生成，10 分钟内有效');
      } catch (e) {
        props.notify('生成失败：' + e.message, 'bad');
      }
      setBusy(false);
    }
    function copy() {
      if (!code) return;
      navigator.clipboard.writeText(code).then(function () {
        props.notify('已复制配对字符串');
      }, function () {
        props.notify('复制失败：浏览器未授权剪贴板', 'bad');
      });
    }
    return /*#__PURE__*/React.createElement("div", {
      className: "grid split"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "PlugZap",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u751F\u6210\u914D\u5BF9\u5B57\u7B26\u4E32")), /*#__PURE__*/React.createElement("div", {
      className: "card-note"
    }, "\u4E00\u6B21\u6027\u5B57\u7B26\u4E32\uFF0C\u7C98\u8D34\u5230 WordPress \u540E\u53F0\u300C\u8BBE\u7F6E \u2192 WP Bot Assistant \u2192 \u8FDE\u63A5 Relay\u300D\u3002 10 \u5206\u949F\u5185\u6709\u6548\u3001\u5355\u6B21\u4F7F\u7528\uFF1B\u91CD\u65B0\u751F\u6210\u4F1A\u4F7F\u65E7\u5B57\u7B26\u4E32\u7ACB\u5373\u5931\u6548\u3002"), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        gap: 8
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn btn-primary",
      onClick: generate,
      disabled: busy
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "KeyRound",
      size: 13
    }), " ", busy ? '生成中…' : '生成'), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: copy,
      disabled: !code
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Copy",
      size: 13
    }), " \u590D\u5236")), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginTop: 16,
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u914D\u5BF9\u5B57\u7B26\u4E32"), /*#__PURE__*/React.createElement("textarea", {
      rows: "4",
      readOnly: true,
      value: code,
      placeholder: "\u751F\u6210\u540E\u663E\u793A\u5728\u8FD9\u91CC",
      style: {
        fontSize: 12,
        letterSpacing: '0.02em'
      }
    }), expires ? /*#__PURE__*/React.createElement("div", {
      className: "help"
    }, "\u6709\u6548\u671F\u81F3 ", expires) : null)), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Info",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u4F7F\u7528\u6B65\u9AA4")), /*#__PURE__*/React.createElement("div", {
      className: "kv-list",
      style: {
        gridTemplateColumns: '22px 1fr',
        gap: '11px 10px'
      }
    }, /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: 'var(--accent)'
      }
    }, "1"), /*#__PURE__*/React.createElement("span", {
      style: {
        fontFamily: 'inherit',
        fontSize: 12.5
      }
    }, "\u5728 WordPress \u5B89\u88C5\u5E76\u542F\u7528 WP Bot Assistant \u63D2\u4EF6"), /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: 'var(--accent)'
      }
    }, "2"), /*#__PURE__*/React.createElement("span", {
      style: {
        fontFamily: 'inherit',
        fontSize: 12.5
      }
    }, "\u8FDB\u5165\u300C\u8BBE\u7F6E \u2192 WP Bot Assistant \u2192 \u8FDE\u63A5 Relay\u300D"), /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: 'var(--accent)'
      }
    }, "3"), /*#__PURE__*/React.createElement("span", {
      style: {
        fontFamily: 'inherit',
        fontSize: 12.5
      }
    }, "\u7C98\u8D34\u914D\u5BF9\u5B57\u7B26\u4E32\uFF0C\u4FDD\u5B58\u540E\u7AD9\u70B9\u51FA\u73B0\u5728\u300C\u7AD9\u70B9\u5217\u8868\u300D"), /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: 'var(--accent)'
      }
    }, "4"), /*#__PURE__*/React.createElement("span", {
      style: {
        fontFamily: 'inherit',
        fontSize: 12.5
      }
    }, "\u56DE\u5230\u7AD9\u70B9\u5217\u8868\u70B9\u300C\u68C0\u67E5\u300D\u786E\u8BA4\u63D2\u4EF6\u63E1\u624B\u6210\u529F")), /*#__PURE__*/React.createElement("div", {
      className: "banner banner-info",
      style: {
        marginTop: 16
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "ShieldCheck",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, "\u914D\u5BF9\u5B57\u7B26\u4E32\u7B49\u4EF7\u4E8E\u7AD9\u70B9\u6CE8\u518C\u51ED\u636E\uFF0C\u8BF7\u901A\u8FC7\u5B89\u5168\u4FE1\u9053\u4F20\u9012\uFF0C\u4E0D\u8981\u8D34\u5728\u516C\u5F00\u6E20\u9053\u3002"))));
  }
  function BindingPage(props) {
    var [busy, setBusy] = useState(false);
    var [code, setCode] = useState('');
    var [instruction, setInstruction] = useState('');
    var [expires, setExpires] = useState('');
    async function generate() {
      setBusy(true);
      try {
        var payload = await api('/admin/api/binding-code', {
          ttl_seconds: 600
        });
        setCode(payload.binding_code);
        setInstruction(payload.instruction || '');
        setExpires(payload.expires_at || '');
        props.notify('绑定码已生成：' + payload.binding_code);
      } catch (e) {
        props.notify('生成失败：' + e.message, 'bad');
      }
      setBusy(false);
    }
    function copy() {
      if (!code) return;
      navigator.clipboard.writeText(code).then(function () {
        props.notify('已复制绑定码');
      }, function () {
        props.notify('复制失败：浏览器未授权剪贴板', 'bad');
      });
    }
    return /*#__PURE__*/React.createElement("div", {
      className: "grid split"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "KeyRound",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u751F\u6210\u7ED1\u5B9A\u7801")), /*#__PURE__*/React.createElement("div", {
      className: "card-note"
    }, "\u5FAE\u4FE1\u63D0\u793A\u300C\u5C1A\u672A\u7ED1\u5B9A\u300D\u65F6\u751F\u6210\u4E00\u6B21\u7ED1\u5B9A\u7801\uFF0C\u968F\u540E\u5728\u5FAE\u4FE1\u91CC\u53D1\u9001\u300C\u7ED1\u5B9A XXXX-XXXX\u300D\u3002 \u9ED8\u8BA4\u7ED1\u5B9A\u5F53\u524D\u7BA1\u7406\u5458\uFF08user_id ", props.session.user ? props.session.user.id : '-', "\uFF09\u3002"), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        gap: 8
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn btn-primary",
      onClick: generate,
      disabled: busy
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "KeyRound",
      size: 13
    }), " ", busy ? '生成中…' : '生成绑定码'), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: copy,
      disabled: !code
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Copy",
      size: 13
    }), " \u590D\u5236")), code ? /*#__PURE__*/React.createElement("div", {
      style: {
        marginTop: 16
      }
    }, /*#__PURE__*/React.createElement("div", {
      className: "code-block"
    }, code), /*#__PURE__*/React.createElement("div", {
      className: "mono",
      style: {
        marginTop: 8,
        lineHeight: 1.7
      }
    }, instruction, expires ? /*#__PURE__*/React.createElement("span", {
      style: {
        display: 'block'
      }
    }, "\u6709\u6548\u671F\u81F3 ", expires, "\uFF0C\u4E00\u6B21\u6709\u6548") : null)) : null), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Info",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u8BF4\u660E")), /*#__PURE__*/React.createElement("div", {
      className: "kv-list"
    }, /*#__PURE__*/React.createElement("dt", null, "\u6709\u6548\u671F"), /*#__PURE__*/React.createElement("dd", null, "10 \u5206\u949F"), /*#__PURE__*/React.createElement("dt", null, "\u4F7F\u7528\u6B21\u6570"), /*#__PURE__*/React.createElement("dd", null, "\u5355\u6B21"), /*#__PURE__*/React.createElement("dt", null, "\u91CD\u65B0\u751F\u6210"), /*#__PURE__*/React.createElement("dd", null, "\u65E7\u7801\u7ACB\u5373\u5931\u6548"), /*#__PURE__*/React.createElement("dt", null, "\u751F\u6548\u8303\u56F4"), /*#__PURE__*/React.createElement("dd", null, "\u5F53\u524D\u7BA1\u7406\u5458\u8D26\u53F7")), /*#__PURE__*/React.createElement("div", {
      className: "banner banner-warn",
      style: {
        marginTop: 16
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, "\u7ED1\u5B9A\u7801\u6CC4\u9732\u7B49\u4E8E\u628A\u8D26\u53F7\u4EA4\u7ED9\u5BF9\u65B9\uFF0C\u751F\u6210\u540E\u8BF7\u52FF\u622A\u56FE\u5916\u53D1\u3002"))));
  }

  /* ================= 任务 ================= */
  function TasksPage(props) {
    var res = useResource(GET.tasks, []);
    var [status, setStatus] = useState('all');
    var [keyword, setKeyword] = useState('');
    var list = res.data && res.data.tasks || [];
    var filtered = useMemo(function () {
      return list.filter(function (t) {
        if (status !== 'all' && t.status !== status) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(t.action || '').toLowerCase().indexOf(k) >= 0 || String(t.id).indexOf(k) >= 0 || String(t.site_id).indexOf(k) >= 0 || String(t.last_error_code || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, status, keyword]);
    var statuses = ['all', 'queued', 'processing', 'pending', 'failed', 'cancelled', 'needs_reconciliation'];
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("div", {
      className: "search"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Search",
      size: 13
    }), /*#__PURE__*/React.createElement("input", {
      type: "text",
      placeholder: "\u641C\u7D22 ID / \u52A8\u4F5C / \u9519\u8BEF\u7801",
      value: keyword,
      onChange: function (e) {
        setKeyword(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("select", {
      style: {
        width: 170
      },
      value: status,
      onChange: function (e) {
        setStatus(e.target.value);
      }
    }, statuses.map(function (s) {
      return /*#__PURE__*/React.createElement("option", {
        key: s,
        value: s
      }, s === 'all' ? '全部状态' : s);
    })), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "count"
    }, filtered.length, " / ", list.length, " \u6761"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }), " \u5237\u65B0")), res.loading && !res.data ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 5
    })) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 60
      }
    }, "ID"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 70
      }
    }, "\u7AD9\u70B9"), /*#__PURE__*/React.createElement("th", null, "\u52A8\u4F5C"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 150
      }
    }, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 80
      }
    }, "\u5C1D\u8BD5"), /*#__PURE__*/React.createElement("th", null, "\u9519\u8BEF"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 150
      }
    }, "\u6B65\u9AA4"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 170
      }
    }, "\u66F4\u65B0\u65F6\u95F4"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 92,
        textAlign: 'right'
      }
    }, "\u64CD\u4F5C"))), /*#__PURE__*/React.createElement("tbody", null, filtered.map(function (t) {
      var retryable = ['failed', 'cancelled'].indexOf(t.status) >= 0;
      var reconcilable = t.status === 'needs_reconciliation';
      return /*#__PURE__*/React.createElement("tr", {
        key: t.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, "#", t.id), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.site_id), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          color: 'var(--text-2)'
        }
      }, t.action), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: t.status
      })), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.attempt_count, "/", t.max_attempts), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.last_error_code || '-'), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        title: (t.steps || []).map(function (s) {
          return s.step_no + '.' + s.type + ' ' + s.status;
        }).join('\n')
      }, t.steps && t.steps.length ? t.failed_step ? '失败于 ' + t.failed_step : t.steps.filter(function (s) {
        return s.status === 'succeeded';
      }).length + '/' + t.steps.length : '-'), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.updated_at), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("div", {
        className: "cell-actions"
      }, ['queued', 'retry_wait'].indexOf(t.status) >= 0 ? /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          props.cancelTask(t.id);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Ban",
        size: 13
      }), " \u53D6\u6D88") : null, retryable ? /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          props.retryTask(t.id);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "RotateCw",
        size: 13
      }), " \u91CD\u8BD5") : null, reconcilable ? /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          props.reconcileTask(t.id);
        },
        title: "\u67E5\u8BE2 WordPress \u771F\u5B9E\u72B6\u6001\uFF0C\u4E0D\u4F1A\u91CD\u65B0\u6267\u884C"
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "SearchCheck",
        size: 13
      }), " \u6838\u5BF9") : null, !retryable && !reconcilable ? /*#__PURE__*/React.createElement("span", {
        className: "mono"
      }, "\u2014") : null)));
    }), filtered.length === 0 ? /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("td", {
      colSpan: "9"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "ListChecks",
      text: list.length ? '没有匹配的任务' : '还没有任务'
    }))) : null))));
  }

  /* ================= 用户 / 身份 / 审计 ================= */
  function UsersPage(props) {
    var res = useResource(GET.users, []);
    var list = res.data && res.data.users || [];
    var [busyId, setBusyId] = useState(null);
    var [prefsUser, setPrefsUser] = useState(null);
    var [prefsForm, setPrefsForm] = useState({
      default_post_status: 'draft',
      default_language: 'zh-CN',
      writing_style: ''
    });
    var [prefsSaving, setPrefsSaving] = useState(false);
    function openPrefs(u) {
      setPrefsUser(u);
      setPrefsForm({
        default_post_status: u.default_post_status || 'draft',
        default_language: u.default_language || 'zh-CN',
        writing_style: u.writing_style || ''
      });
    }
    async function savePrefs() {
      if (!prefsUser) return;
      setPrefsSaving(true);
      try {
        await api('/admin/api/users/' + prefsUser.id, prefsForm, 'PATCH');
        props.notify('已保存「' + prefsUser.display_name + '」的内容偏好');
        setPrefsUser(null);
        res.reload();
      } catch (e) {
        props.notify('保存失败：' + e.message, 'bad');
      }
      setPrefsSaving(false);
    }
    async function toggleAuto(u) {
      setBusyId(u.id);
      try {
        await api('/admin/api/users/' + u.id, {
          auto_confirm: !u.auto_confirm
        }, 'PATCH');
        props.notify('已' + (u.auto_confirm ? '关闭' : '开启') + '「' + u.display_name + '」的自动确认');
        res.reload();
      } catch (e) {
        props.notify('保存失败：' + e.message, 'bad');
      }
      setBusyId(null);
    }
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "count"
    }, list.length, " \u4E2A\u7528\u6237"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }), " \u5237\u65B0")), res.loading && !res.data ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 4
    })) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : list.length === 0 ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "Users",
      text: "\u8FD8\u6CA1\u6709\u7528\u6237"
    })) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 70
      }
    }, "ID"), /*#__PURE__*/React.createElement("th", null, "\u663E\u793A\u540D"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 110
      }
    }, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 190
      }
    }, "\u521B\u5EFA\u65F6\u95F4"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 220
      }
    }, "\u81EA\u52A8\u786E\u8BA4 / \u504F\u597D"))), /*#__PURE__*/React.createElement("tbody", null, list.map(function (u) {
      return /*#__PURE__*/React.createElement("tr", {
        key: u.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, u.id), /*#__PURE__*/React.createElement("td", {
        style: {
          color: 'var(--text)'
        }
      }, u.display_name), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: u.status
      })), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, u.created_at), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("div", {
        className: "cell-actions"
      }, /*#__PURE__*/React.createElement("button", {
        className: 'btn ' + (u.auto_confirm ? 'btn-primary' : ''),
        disabled: busyId === u.id,
        onClick: function () {
          toggleAuto(u);
        },
        title: "\u5F00\u542F\u540E\u8BE5\u7528\u6237\u7684\u53D1\u5E03/\u5220\u9664/\u5BA1\u6838\u7B49\u9AD8\u98CE\u9669\u64CD\u4F5C\u4F1A\u76F4\u63A5\u6267\u884C\uFF0C\u4E0D\u518D\u8981\u6C42\u786E\u8BA4\u7801"
      }, u.auto_confirm ? '已开启' : '未开启'), /*#__PURE__*/React.createElement("button", {
        className: "btn btn-ghost",
        onClick: function () {
          openPrefs(u);
        },
        title: "\u9ED8\u8BA4\u6587\u7AE0\u72B6\u6001 / \u8BED\u8A00 / \u5199\u4F5C\u98CE\u683C"
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Settings2",
        size: 13
      }), " \u504F\u597D"))));
    })))), prefsUser ? /*#__PURE__*/React.createElement(Modal, {
      title: '内容偏好 · ' + prefsUser.display_name,
      icon: "Settings2",
      onClose: function () {
        setPrefsUser(null);
      },
      footer: /*#__PURE__*/React.createElement(React.Fragment, null, /*#__PURE__*/React.createElement("button", {
        className: "btn",
        onClick: function () {
          setPrefsUser(null);
        }
      }, "\u53D6\u6D88"), /*#__PURE__*/React.createElement("button", {
        className: "btn btn-primary",
        onClick: savePrefs,
        disabled: prefsSaving
      }, "\u4FDD\u5B58"))
    }, /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u9ED8\u8BA4\u6587\u7AE0\u72B6\u6001"), /*#__PURE__*/React.createElement("select", {
      value: prefsForm.default_post_status,
      onChange: function (e) {
        setPrefsForm({
          default_post_status: e.target.value,
          default_language: prefsForm.default_language,
          writing_style: prefsForm.writing_style
        });
      }
    }, /*#__PURE__*/React.createElement("option", {
      value: "draft"
    }, "\u8349\u7A3F\uFF08draft\uFF09"), /*#__PURE__*/React.createElement("option", {
      value: "pending"
    }, "\u5F85\u5BA1\uFF08pending\uFF09"))), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u9ED8\u8BA4\u8BED\u8A00"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: prefsForm.default_language,
      placeholder: "zh-CN",
      onChange: function (e) {
        setPrefsForm({
          default_post_status: prefsForm.default_post_status,
          default_language: e.target.value,
          writing_style: prefsForm.writing_style
        });
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u5199\u4F5C\u98CE\u683C"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: prefsForm.writing_style,
      placeholder: "\u4F8B\u5982\uFF1A\u7B80\u6D01\u3001\u53E3\u8BED\u5316",
      onChange: function (e) {
        setPrefsForm({
          default_post_status: prefsForm.default_post_status,
          default_language: prefsForm.default_language,
          writing_style: e.target.value
        });
      }
    })), /*#__PURE__*/React.createElement("p", {
      className: "help"
    }, "\u9ED8\u8BA4\u72B6\u6001\u53EA\u652F\u6301\u8349\u7A3F/\u5F85\u5BA1\uFF1B\u5199\u4F5C\u98CE\u683C\u4F1A\u6CE8\u5165 AI \u63D0\u793A\u3002")) : null);
  }
  function PrincipalsPage(props) {
    var res = useResource(GET.principals, []);
    var [removing, setRemoving] = useState(null);
    var [busy, setBusy] = useState(false);
    var list = res.data && res.data.principals || [];
    async function revoke() {
      if (!removing) return;
      setBusy(true);
      try {
        await api('/admin/api/principals/' + removing.id + '/revoke', {});
        props.notify('已解绑身份 ' + removing.id);
        setRemoving(null);
        res.reload();
      } catch (e) {
        props.notify('解绑失败：' + e.message, 'bad');
      }
      setBusy(false);
    }
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "count"
    }, list.length, " \u4E2A\u8EAB\u4EFD"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }), " \u5237\u65B0")), res.loading && !res.data ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 4
    })) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : list.length === 0 ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "Fingerprint",
      text: "\u8FD8\u6CA1\u6709\u7ED1\u5B9A\u5FAE\u4FE1\u8EAB\u4EFD"
    })) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 60
      }
    }, "ID"), /*#__PURE__*/React.createElement("th", null, "\u7528\u6237"), /*#__PURE__*/React.createElement("th", null, "\u5FAE\u4FE1\u5916\u90E8 ID"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 110
      }
    }, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 190
      }
    }, "\u7ED1\u5B9A\u65F6\u95F4"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 92,
        textAlign: 'right'
      }
    }, "\u64CD\u4F5C"))), /*#__PURE__*/React.createElement("tbody", null, list.map(function (p) {
      return /*#__PURE__*/React.createElement("tr", {
        key: p.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, p.id), /*#__PURE__*/React.createElement("td", {
        style: {
          color: 'var(--text)'
        }
      }, p.display_name), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          wordBreak: 'break-all'
        }
      }, p.external_user_id), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: p.status === 'active' ? 'active' : 'disabled'
      })), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, p.bound_at || '-'), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("div", {
        className: "cell-actions"
      }, p.status === 'active' ? /*#__PURE__*/React.createElement("button", {
        className: "icon-btn danger",
        title: "\u89E3\u7ED1",
        onClick: function () {
          setRemoving(p);
        }
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Unlink",
        size: 13
      })) : /*#__PURE__*/React.createElement("span", {
        className: "mono"
      }, "\u2014"))));
    })))), removing ? /*#__PURE__*/React.createElement(Modal, {
      title: "\u89E3\u7ED1\u5FAE\u4FE1\u8EAB\u4EFD",
      icon: "Unlink",
      onClose: function () {
        setRemoving(null);
      },
      footer: /*#__PURE__*/React.createElement(React.Fragment, null, /*#__PURE__*/React.createElement("button", {
        className: "btn",
        onClick: function () {
          setRemoving(null);
        }
      }, "\u53D6\u6D88"), /*#__PURE__*/React.createElement("button", {
        className: "btn btn-danger",
        onClick: revoke,
        disabled: busy
      }, /*#__PURE__*/React.createElement(Icon, {
        name: "Unlink",
        size: 13
      }), " \u786E\u8BA4\u89E3\u7ED1"))
    }, /*#__PURE__*/React.createElement("div", {
      className: "banner banner-warn"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), /*#__PURE__*/React.createElement("span", null, "\u89E3\u7ED1 ", /*#__PURE__*/React.createElement("b", null, removing.display_name), " \u540E\uFF0C\u8BE5\u5FAE\u4FE1\u5C06\u7ACB\u5373\u5931\u53BB\u8BBF\u95EE\u6743\u9650\uFF0C\u9700\u8981\u91CD\u65B0\u751F\u6210\u7ED1\u5B9A\u7801\u624D\u80FD\u6062\u590D\u3002"))) : null);
  }
  function AuditPage() {
    var res = useResource(GET.audit, []);
    var [keyword, setKeyword] = useState('');
    var list = res.data && res.data.audit || [];
    var filtered = useMemo(function () {
      if (!keyword) return list;
      var k = keyword.toLowerCase();
      return list.filter(function (r) {
        return String(r.event_type || '').toLowerCase().indexOf(k) >= 0 || String(r.actor_type || '').toLowerCase().indexOf(k) >= 0 || String(r.error_code || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, keyword]);
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("div", {
      className: "search"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Search",
      size: 13
    }), /*#__PURE__*/React.createElement("input", {
      type: "text",
      placeholder: "\u641C\u7D22\u4E8B\u4EF6 / \u4E3B\u4F53 / \u9519\u8BEF\u7801",
      value: keyword,
      onChange: function (e) {
        setKeyword(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "count"
    }, filtered.length, " / ", list.length, " \u6761"), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }), " \u5237\u65B0")), res.loading && !res.data ? /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 5
    })) : res.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 190
      }
    }, "\u65F6\u95F4"), /*#__PURE__*/React.createElement("th", null, "\u4E8B\u4EF6"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 150
      }
    }, "\u4E3B\u4F53"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 100
      }
    }, "\u7ED3\u679C"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 150
      }
    }, "\u9519\u8BEF\u7801"))), /*#__PURE__*/React.createElement("tbody", null, filtered.map(function (r, i) {
      return /*#__PURE__*/React.createElement("tr", {
        key: i
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, r.created_at), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          color: 'var(--text-2)'
        }
      }, r.event_type), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, r.actor_type, r.actor_id ? '#' + r.actor_id : ''), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement(Badge, {
        status: r.result === 'success' ? 'active' : 'error'
      }, r.result)), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, r.error_code || '-'));
    }), filtered.length === 0 ? /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("td", {
      colSpan: "5"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "ScrollText",
      text: "\u6CA1\u6709\u5339\u914D\u7684\u5BA1\u8BA1\u8BB0\u5F55"
    }))) : null))));
  }

  /* ================= 日志与诊断 ================= */
  function DiagnosticsPage(props) {
    var logs = useResource(GET.logs, []);
    var timings = useResource(GET.timings, []);
    var [live, setLive] = useState(true);
    var [level, setLevel] = useState('all');
    var [keyword, setKeyword] = useState('');
    var [store, setStore] = useState([]);
    var timerRef = useRef(null);
    useEffect(function () {
      if (logs.data && logs.data.logs) setStore(logs.data.logs);
    }, [logs.data]);
    useEffect(function () {
      if (!live) {
        if (timerRef.current) clearInterval(timerRef.current);
        return;
      }
      timerRef.current = setInterval(function () {
        logs.reload();
      }, 3000);
      return function () {
        clearInterval(timerRef.current);
      };
    }, [live]);
    var timingList = timings.data && timings.data.timings || [];
    var stats = useMemo(function () {
      if (!timingList.length) return null;
      var total = 0,
        max = 0;
      timingList.forEach(function (t) {
        var d = Number(t.duration_ms) || 0;
        total += d;
        if (d > max) max = d;
      });
      return {
        avg: Math.round(total / timingList.length),
        max: max,
        count: timingList.length
      };
    }, [timingList]);
    var filtered = useMemo(function () {
      return store.filter(function (item) {
        if (level !== 'all' && item.level !== level) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(item.message || '').toLowerCase().indexOf(k) >= 0 || item.fields && JSON.stringify(item.fields).toLowerCase().indexOf(k) >= 0;
      });
    }, [store, level, keyword]);
    function lines() {
      return store.map(function (item) {
        var extra = '';
        if (item.fields) {
          extra = '  ' + Object.keys(item.fields).map(function (k) {
            return k + '=' + item.fields[k];
          }).join(' ');
        }
        return item.ts + '  ' + item.level + '  ' + item.message + extra;
      }).join('\n');
    }
    function copyLogs() {
      var text = lines();
      if (!text) {
        props.notify('暂无日志可复制', 'bad');
        return;
      }
      navigator.clipboard.writeText(text).then(function () {
        props.notify('已复制 ' + store.length + ' 条日志');
      }, function () {
        props.notify('复制失败：浏览器未授权剪贴板', 'bad');
      });
    }
    function downloadLogs() {
      var text = lines();
      if (!text) {
        props.notify('暂无日志可下载', 'bad');
        return;
      }
      var blob = new Blob([text], {
        type: 'text/plain;charset=utf-8'
      });
      var url = URL.createObjectURL(blob);
      var a = document.createElement('a');
      a.href = url;
      a.download = 'wpbot-relay-logs-' + new Date().toISOString().replace(/[:.]/g, '-') + '.txt';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    }
    return /*#__PURE__*/React.createElement("div", {
      className: "grid split"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Terminal",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u8FD0\u884C\u65E5\u5FD7"), /*#__PURE__*/React.createElement("span", {
      className: 'live' + (live ? ' on' : '')
    }, /*#__PURE__*/React.createElement("i", null), live ? '每 3 秒刷新' : '已暂停'), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: live ? '暂停自动刷新' : '恢复自动刷新',
      onClick: function () {
        setLive(!live);
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: live ? 'Pause' : 'Play',
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-ghost",
      title: "\u5BFC\u51FA\u6700\u8FD1 20 \u6761\u5165\u7AD9\u6D88\u606F\u7684\u5F15\u7528\u7ED3\u6784\uFF08JSON\uFF09\uFF0C\u7528\u4E8E\u6392\u67E5\u5F15\u7528\u4E0D\u751F\u6548",
      onClick: function () {
        window.open('/admin/api/diagnostics/quote', '_blank');
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Download",
      size: 13
    }), " \u5F15\u7528\u8BCA\u65AD"), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u7ACB\u5373\u5237\u65B0",
      onClick: logs.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u590D\u5236\u5168\u90E8",
      onClick: copyLogs
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Copy",
      size: 13
    })), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u4E0B\u8F7D .txt",
      onClick: downloadLogs
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Download",
      size: 13
    }))), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        gap: 8,
        marginBottom: 10,
        flexWrap: 'wrap'
      }
    }, /*#__PURE__*/React.createElement("div", {
      className: "search",
      style: {
        flex: 1,
        minWidth: 150
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Search",
      size: 13
    }), /*#__PURE__*/React.createElement("input", {
      type: "text",
      placeholder: "\u8FC7\u6EE4\u65E5\u5FD7\u5185\u5BB9",
      value: keyword,
      onChange: function (e) {
        setKeyword(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("select", {
      style: {
        width: 110
      },
      value: level,
      onChange: function (e) {
        setLevel(e.target.value);
      }
    }, /*#__PURE__*/React.createElement("option", {
      value: "all"
    }, "\u5168\u90E8\u7EA7\u522B"), /*#__PURE__*/React.createElement("option", {
      value: "INFO"
    }, "INFO"), /*#__PURE__*/React.createElement("option", {
      value: "WARN"
    }, "WARN"), /*#__PURE__*/React.createElement("option", {
      value: "ERROR"
    }, "ERROR"), /*#__PURE__*/React.createElement("option", {
      value: "DEBUG"
    }, "DEBUG")), /*#__PURE__*/React.createElement("span", {
      className: "count",
      style: {
        alignSelf: 'center'
      }
    }, filtered.length, " \u6761")), logs.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), logs.error) : null, /*#__PURE__*/React.createElement("div", {
      className: "log-box"
    }, filtered.length === 0 ? /*#__PURE__*/React.createElement(Empty, {
      icon: "Terminal",
      text: "\u6682\u65E0\u65E5\u5FD7"
    }) : filtered.map(function (item, i) {
      var keys = item.fields ? Object.keys(item.fields) : [];
      return /*#__PURE__*/React.createElement("div", {
        key: i,
        className: 'log-row ' + String(item.level).toLowerCase()
      }, /*#__PURE__*/React.createElement("span", {
        className: "t"
      }, item.ts), /*#__PURE__*/React.createElement("span", {
        className: 'lvl lvl-' + item.level
      }, item.level), /*#__PURE__*/React.createElement("span", null, /*#__PURE__*/React.createElement("div", {
        className: "m"
      }, item.message), keys.length ? /*#__PURE__*/React.createElement("div", {
        className: "f"
      }, keys.map(function (k) {
        return k + '=' + item.fields[k];
      }).join('  ')) : null));
    }))), /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Gauge",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u6D88\u606F\u8017\u65F6"), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u5237\u65B0",
      onClick: timings.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 13
    }))), /*#__PURE__*/React.createElement("div", {
      className: "card-note"
    }, "\u6700\u65B0 20 \u6761\uFF1Bduration_ms \u504F\u9AD8\u8BF4\u660E\u5361\u5728\u6A21\u578B\u6216 WordPress \u8C03\u7528\u3002"), stats ? /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'grid',
        gridTemplateColumns: 'repeat(3,1fr)',
        gap: 10,
        marginBottom: 12
      }
    }, /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "lab",
      style: {
        fontSize: 10,
        color: '#6f6e69',
        letterSpacing: '.1em'
      }
    }, "SAMPLE"), /*#__PURE__*/React.createElement("div", {
      style: {
        fontSize: 17,
        fontWeight: 600
      }
    }, stats.count)), /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "lab",
      style: {
        fontSize: 10,
        color: '#6f6e69',
        letterSpacing: '.1em'
      }
    }, "AVG"), /*#__PURE__*/React.createElement("div", {
      style: {
        fontSize: 17,
        fontWeight: 600
      }
    }, stats.avg, /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        fontSize: 10,
        marginLeft: 3
      }
    }, "ms"))), /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "lab",
      style: {
        fontSize: 10,
        color: '#6f6e69',
        letterSpacing: '.1em'
      }
    }, "MAX"), /*#__PURE__*/React.createElement("div", {
      style: {
        fontSize: 17,
        fontWeight: 600,
        color: stats.max > 15000 ? 'var(--amber)' : 'inherit'
      }
    }, stats.max, /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        fontSize: 10,
        marginLeft: 3
      }
    }, "ms")))) : null, timings.error ? /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), timings.error) : timingList.length === 0 ? /*#__PURE__*/React.createElement(Empty, {
      icon: "Gauge",
      text: "\u8FD8\u6CA1\u6709\u8017\u65F6\u8BB0\u5F55"
    }) : /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap",
      style: {
        maxHeight: 344,
        overflow: 'auto'
      }
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", null, "\u65F6\u95F4"), /*#__PURE__*/React.createElement("th", {
      style: {
        width: 88
      }
    }, "\u8017\u65F6"), /*#__PURE__*/React.createElement("th", null, "\u7ED3\u679C"))), /*#__PURE__*/React.createElement("tbody", null, timingList.map(function (t, i) {
      var slow = Number(t.duration_ms) > 15000;
      return /*#__PURE__*/React.createElement("tr", {
        key: i
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, t.at), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          color: slow ? 'var(--amber)' : 'var(--text-2)'
        }
      }, t.duration_ms), /*#__PURE__*/React.createElement("td", {
        className: "mono",
        style: {
          fontSize: 11
        }
      }, t.outcome || '-', t.error_code ? ' / ' + t.error_code : '', t.request_id ? /*#__PURE__*/React.createElement("div", {
        style: {
          color: '#5f5e5a'
        }
      }, t.request_id) : null));
    })))))));
  }

  /* ================= 运行配置 ================= */
  function SystemPage(props) {
    var system = useResource(GET.system, []);
    var d = system.data || {};
    var schema = d.schema || {};
    var ai = d.ai || {};
    var limits = d.limits || {};
    var sites = d.sites || [];
    function card(label, value, sub) {
      return /*#__PURE__*/React.createElement("div", {
        className: "stat"
      }, /*#__PURE__*/React.createElement("div", {
        className: "lab"
      }, label), /*#__PURE__*/React.createElement("div", {
        className: "val"
      }, value || '-'), sub ? /*#__PURE__*/React.createElement("div", {
        className: "sub"
      }, sub) : null);
    }
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "tbl-toolbar"
    }, /*#__PURE__*/React.createElement("div", {
      className: "tbl-title"
    }, "\u8FD0\u884C\u73AF\u5883"), /*#__PURE__*/React.createElement("button", {
      className: "btn btn-ghost",
      onClick: function () {
        system.reload();
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RotateCw",
      size: 13
    }), " \u5237\u65B0")), /*#__PURE__*/React.createElement("div", {
      className: "grid c4",
      style: {
        marginBottom: 14
      }
    }, card('Relay 版本', d.relay_version, d.os_arch), card('Go 版本', (d.go_version || '').replace('go', 'Go '), '启动于 ' + (d.started_at || '-')), card('运行时长', d.uptime_seconds ? formatDuration(d.uptime_seconds) : '-', '进程启动至今'), card('数据库版本', schema.applied ? 'v' + schema.applied : '-', schema.up_to_date ? '已是最新' : '期望 v' + (schema.expected || '?'))), /*#__PURE__*/React.createElement("div", {
      className: "grid c4",
      style: {
        marginBottom: 14
      }
    }, card('AI 模型', ai.enabled ? ai.model || '已启用' : '未启用', ai.provider ? '提供方 ' + ai.provider : '在系统设置中配置'), card('限流/分钟', String(limits.rate_limit_per_minute || 0), '确认有效期 ' + (limits.confirmation_ttl_seconds || 0) + ' 秒'), card('去重保留', (limits.dedup_retention_hours || 0) + ' 小时', 'WordPress 超时 ' + (limits.wp_http_timeout_ms || 0) + ' ms'), card('SSRF 私网', limits.ssrf_allow_private ? '允许' : '禁止', '每页上限 ' + (limits.wp_per_page_max || 0))), /*#__PURE__*/React.createElement("div", {
      className: "tbl-wrap"
    }, /*#__PURE__*/React.createElement("table", null, /*#__PURE__*/React.createElement("thead", null, /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("th", {
      style: {
        width: 60
      }
    }, "ID"), /*#__PURE__*/React.createElement("th", null, "\u7AD9\u70B9"), /*#__PURE__*/React.createElement("th", null, "\u72B6\u6001"), /*#__PURE__*/React.createElement("th", null, "WordPress"), /*#__PURE__*/React.createElement("th", null, "\u63D2\u4EF6"))), /*#__PURE__*/React.createElement("tbody", null, sites.map(function (site) {
      return /*#__PURE__*/React.createElement("tr", {
        key: site.id
      }, /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, site.id), /*#__PURE__*/React.createElement("td", null, site.name, /*#__PURE__*/React.createElement("div", {
        className: "sub mono"
      }, site.url)), /*#__PURE__*/React.createElement("td", null, /*#__PURE__*/React.createElement("span", {
        className: 'pill ' + (site.status === 'active' ? 'ok' : 'warn')
      }, site.status)), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, site.wp_version || '-'), /*#__PURE__*/React.createElement("td", {
        className: "mono"
      }, site.plugin_version || '-'));
    }), sites.length === 0 ? /*#__PURE__*/React.createElement("tr", null, /*#__PURE__*/React.createElement("td", {
      colSpan: "5"
    }, /*#__PURE__*/React.createElement(Empty, {
      icon: "Globe",
      text: "\u5C1A\u672A\u63A5\u5165\u7AD9\u70B9"
    }))) : null))));
  }
  function SettingsPage(props) {
    var res = useResource(GET.settings, []);
    var [form, setForm] = useState(null);
    var [apiKey, setApiKey] = useState('');
    var [saving, setSaving] = useState(false);
    var [testing, setTesting] = useState(false);
    var [testResult, setTestResult] = useState(null);
    useEffect(function () {
      if (!res.data) return;
      var v = res.data.values || {};
      setForm({
        aiEnabled: !!v['ai.enabled'],
        provider: v['ai.provider'] || 'openai',
        baseUrl: v['ai.base_url'] || '',
        model: v['ai.model'] || '',
        timeout: v['ai.timeout_ms'] || 30000,
        tokens: v['ai.max_output_tokens'] !== undefined ? v['ai.max_output_tokens'] : 1024,
        turns: v['ai.context_turns'] !== undefined ? v['ai.context_turns'] : 10,
        rate: v['rate_limit.per_minute'] || 30,
        confirmTtl: v['confirmation.ttl_seconds'] || 300,
        dedup: v['dedup.retention_hours'] || 72,
        wpTimeout: v['wp.http_timeout_ms'] || 15000,
        wpPerPage: v['wp.per_page_max'] || 50,
        poll: v['site_events.poll_seconds'] || 60,
        ssrf: !!v['ssrf.allow_private_networks']
      });
      setApiKey('');
    }, [res.data]);
    function set(key, value) {
      setForm(function (f) {
        return Object.assign({}, f, {
          [key]: value
        });
      });
    }
    async function save() {
      if (!form) return;
      setSaving(true);
      try {
        var values = {
          'ai.enabled': form.aiEnabled,
          'ai.provider': form.provider,
          'ai.base_url': form.baseUrl.trim(),
          'ai.model': form.model.trim(),
          'ai.timeout_ms': Number(form.timeout),
          'ai.max_output_tokens': Number(form.tokens),
          'ai.context_turns': Number(form.turns),
          'rate_limit.per_minute': Number(form.rate),
          'confirmation.ttl_seconds': Number(form.confirmTtl),
          'dedup.retention_hours': Number(form.dedup),
          'wp.http_timeout_ms': Number(form.wpTimeout),
          'wp.per_page_max': Number(form.wpPerPage),
          'site_events.poll_seconds': Number(form.poll),
          'ssrf.allow_private_networks': form.ssrf
        };
        if (apiKey) values['ai.api_key'] = apiKey;
        var payload = await api('/admin/api/settings', {
          values: values
        }, 'PUT');
        props.notify('配置已保存并生效：' + ((payload.updated || []).join('、') || '无变更'));
        setApiKey('');
        res.reload();
      } catch (e) {
        props.notify('保存失败：' + e.message, 'bad');
      }
      setSaving(false);
    }
    async function testAI() {
      setTesting(true);
      setTestResult({
        tone: 'info',
        text: '正在测试…'
      });
      try {
        var payload = await api('/admin/api/ai/test', {
          prompt: '只回复：pong'
        });
        setTestResult({
          tone: 'ok',
          text: 'AI 正常：model=' + payload.model + '，耗时 ' + payload.latency_ms + 'ms'
        });
      } catch (e) {
        setTestResult({
          tone: 'bad',
          text: 'AI 测试失败：' + e.message
        });
      }
      setTesting(false);
    }
    if (res.loading && !res.data) return /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement(Skeleton, {
      rows: 8
    }));
    if (res.error) return /*#__PURE__*/React.createElement("div", {
      className: "banner banner-bad"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "AlertTriangle",
      size: 14
    }), res.error);
    if (!form) return null;
    var overridden = res.data && res.data.overridden || [];
    return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "grid c2"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Sparkles",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "AI \u7F16\u6392")), /*#__PURE__*/React.createElement("label", {
      className: "switch",
      style: {
        marginBottom: 14
      }
    }, /*#__PURE__*/React.createElement("input", {
      type: "checkbox",
      checked: form.aiEnabled,
      onChange: function (e) {
        set('aiEnabled', e.target.checked);
      }
    }), /*#__PURE__*/React.createElement("span", null, "\u542F\u7528 AI \u7F16\u6392")), /*#__PURE__*/React.createElement("div", {
      className: "row c2"
    }, /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "Provider"), /*#__PURE__*/React.createElement("select", {
      value: form.provider,
      onChange: function (e) {
        set('provider', e.target.value);
      }
    }, /*#__PURE__*/React.createElement("option", {
      value: "openai"
    }, "openai"), /*#__PURE__*/React.createElement("option", {
      value: "deepseek"
    }, "deepseek"), /*#__PURE__*/React.createElement("option", {
      value: "openai_compatible"
    }, "openai_compatible"))), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u6A21\u578B ID"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: form.model,
      placeholder: "\u5B98\u65B9\u6587\u6863\u6838\u5B9E\u7684\u6A21\u578B ID",
      onChange: function (e) {
        set('model', e.target.value);
      }
    }))), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "Base URL"), /*#__PURE__*/React.createElement("input", {
      type: "text",
      value: form.baseUrl,
      placeholder: "https://api.openai.com/v1",
      onChange: function (e) {
        set('baseUrl', e.target.value);
      }
    }), /*#__PURE__*/React.createElement("div", {
      className: "help"
    }, "openai_compatible \u5FC5\u586B\uFF0C\u4E14\u5FC5\u987B\u662F HTTPS\u3002")), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "API Key"), /*#__PURE__*/React.createElement("input", {
      type: "password",
      autoComplete: "new-password",
      value: apiKey,
      placeholder: "\u5DF2\u914D\u7F6E\u5219\u7559\u7A7A\u8868\u793A\u4E0D\u4FEE\u6539",
      onChange: function (e) {
        setApiKey(e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "row c3"
    }, /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u8D85\u65F6\uFF08ms\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "1000",
      max: "120000",
      value: form.timeout,
      onChange: function (e) {
        set('timeout', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u6700\u5927\u8F93\u51FA tokens\uFF080 = \u4E0D\u9650\u5236\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "0",
      max: "1000000",
      value: form.tokens,
      onChange: function (e) {
        set('tokens', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u4E0A\u4E0B\u6587\uFF08\u8F6E\uFF0C0 = \u4E0D\u9650\u5236\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "0",
      max: "10000",
      value: form.turns,
      onChange: function (e) {
        set('turns', e.target.value);
      }
    }))), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 10,
        marginTop: 16,
        flexWrap: 'wrap'
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: testAI,
      disabled: testing
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "FlaskConical",
      size: 13
    }), " ", testing ? '测试中…' : '测试 AI 连接'), testResult ? /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: testResult.tone === 'bad' ? '#ef7269' : testResult.tone === 'ok' ? '#57c46a' : 'var(--muted)',
        fontSize: 11.5
      }
    }, testResult.text) : null)), /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Timer",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "\u9650\u6D41\u3001\u786E\u8BA4\u4E0E\u53BB\u91CD")), /*#__PURE__*/React.createElement("div", {
      className: "row c3"
    }, /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u6BCF\u5206\u949F\u9650\u6D41"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "1",
      max: "6000",
      value: form.rate,
      onChange: function (e) {
        set('rate', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u786E\u8BA4\u6709\u6548\u671F\uFF08s\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "60",
      max: "900",
      value: form.confirmTtl,
      onChange: function (e) {
        set('confirmTtl', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field",
      style: {
        marginBottom: 0
      }
    }, /*#__PURE__*/React.createElement("label", null, "\u53BB\u91CD\u4FDD\u7559\uFF08h\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "1",
      max: "8760",
      value: form.dedup,
      onChange: function (e) {
        set('dedup', e.target.value);
      }
    })))), /*#__PURE__*/React.createElement("div", {
      className: "card"
    }, /*#__PURE__*/React.createElement("div", {
      className: "card-head"
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "ServerCog",
      size: 14
    }), /*#__PURE__*/React.createElement("h3", null, "WordPress \u4E0E\u5B89\u5168")), /*#__PURE__*/React.createElement("div", {
      className: "row c3"
    }, /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "WP \u8D85\u65F6\uFF08ms\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "1000",
      max: "120000",
      value: form.wpTimeout,
      onChange: function (e) {
        set('wpTimeout', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u5206\u9875\u4E0A\u9650"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "1",
      max: "100",
      value: form.wpPerPage,
      onChange: function (e) {
        set('wpPerPage', e.target.value);
      }
    })), /*#__PURE__*/React.createElement("div", {
      className: "field"
    }, /*#__PURE__*/React.createElement("label", null, "\u4E8B\u4EF6\u8F6E\u8BE2\uFF08s\uFF09"), /*#__PURE__*/React.createElement("input", {
      type: "number",
      min: "10",
      max: "3600",
      value: form.poll,
      onChange: function (e) {
        set('poll', e.target.value);
      }
    }))), /*#__PURE__*/React.createElement("label", {
      className: "switch"
    }, /*#__PURE__*/React.createElement("input", {
      type: "checkbox",
      checked: form.ssrf,
      onChange: function (e) {
        set('ssrf', e.target.checked);
      }
    }), /*#__PURE__*/React.createElement("span", null, "\u5141\u8BB8\u8BBF\u95EE\u79C1\u7F51 / \u73AF\u56DE\u7AD9\u70B9 ", /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        color: 'var(--amber)'
      }
    }, "\u9AD8\u98CE\u9669"))), /*#__PURE__*/React.createElement("div", {
      className: "help",
      style: {
        fontSize: 10.5,
        color: '#6b6a66',
        marginTop: 6,
        marginLeft: 39
      }
    }, "\u5173\u95ED\u65F6 Relay \u4F1A\u62D2\u7EDD\u89E3\u6790\u5230\u5185\u7F51\u5730\u5740\u7684\u7AD9\u70B9 URL\uFF0C\u4EC5\u5728\u786E\u6709\u8BC4\u5BA1\u4F9D\u636E\u65F6\u5F00\u542F\u3002")))), /*#__PURE__*/React.createElement("div", {
      style: {
        display: 'flex',
        alignItems: 'center',
        gap: 12,
        marginTop: 16,
        flexWrap: 'wrap'
      }
    }, /*#__PURE__*/React.createElement("button", {
      className: "btn btn-primary",
      onClick: save,
      disabled: saving
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Save",
      size: 13
    }), " ", saving ? '保存中…' : '保存配置'), /*#__PURE__*/React.createElement("button", {
      className: "btn",
      onClick: res.reload
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RotateCcw",
      size: 13
    }), " \u91CD\u65B0\u8BFB\u53D6"), /*#__PURE__*/React.createElement("span", {
      className: "mono",
      style: {
        fontSize: 11
      }
    }, overridden.length ? '已覆盖环境变量的键：' + overridden.join('、') : '当前使用环境变量默认值')));
  }

  /* ================= 应用外壳 ================= */
  function App() {
    var [session, setSession] = useState(null);
    var [bootError, setBootError] = useState('');
    var [page, setPage] = useState('overview');
    var [refreshKey, setRefreshKey] = useState(0);
    var [toast, setToast] = useState(null);
    var [navOpen, setNavOpen] = useState(false);
    var toastTimer = useRef(null);
    function notify(message, tone) {
      setToast({
        message: message,
        tone: tone || 'ok'
      });
      if (toastTimer.current) clearTimeout(toastTimer.current);
      toastTimer.current = setTimeout(function () {
        setToast(null);
      }, 4200);
    }
    async function loadSession() {
      try {
        var s = await api('/admin/api/session');
        if (s.authenticated) CSRF = s.csrf || CSRF;
        setSession(s);
        setBootError('');
      } catch (e) {
        setBootError(e.message);
        setSession({
          authenticated: false,
          has_credential: true
        });
      }
    }
    useEffect(function () {
      loadSession();
    }, []);
    async function retryTask(id) {
      try {
        await api('/admin/api/tasks/' + id + '/retry', {});
        notify('任务 #' + id + ' 已重新入队');
        setRefreshKey(function (k) {
          return k + 1;
        });
      } catch (e) {
        notify('重试失败：' + e.message, 'bad');
      }
    }
    async function cancelTask(id) {
      try {
        await api('/admin/api/tasks/' + id + '/cancel', {});
        notify('任务 #' + id + ' 已取消');
        setRefreshKey(function (k) {
          return k + 1;
        });
      } catch (e) {
        notify('取消失败：' + e.message, 'bad');
      }
    }
    async function reconcileTask(id) {
      try {
        var result = await api('/admin/api/tasks/' + id + '/reconcile', {});
        var label = {
          succeeded: '已确认完成',
          not_occurred: '确认未执行（可重试）',
          unknown: '仍无法判断'
        }[result.outcome] || result.outcome;
        notify('任务 #' + id + ' 核对结果：' + label + (result.detail ? '（' + result.detail + '）' : ''));
        setRefreshKey(function (k) {
          return k + 1;
        });
      } catch (e) {
        notify('核对失败：' + e.message, 'bad');
      }
    }
    async function logout() {
      try {
        await api('/admin/api/logout', {});
      } catch (e) {/* 忽略 */}
      CSRF = '';
      setSession({
        authenticated: false,
        has_credential: true
      });
      setPage('overview');
    }
    if (!session) {
      return /*#__PURE__*/React.createElement("div", {
        className: "boot"
      }, "\u6B63\u5728\u6821\u9A8C\u4F1A\u8BDD\u2026");
    }
    if (!session.authenticated) {
      return /*#__PURE__*/React.createElement("div", null, /*#__PURE__*/React.createElement(LoginView, {
        hasCredential: session.has_credential,
        notice: bootError,
        onLogin: function (payload) {
          CSRF = payload.csrf || '';
          setBootError('');
          notify('登录成功：' + payload.user.name);
          loadSession();
        }
      }), toast ? /*#__PURE__*/React.createElement(Toast, {
        toast: toast
      }) : null);
    }
    var meta = PAGE_META[page] || PAGE_META.overview;
    var props = {
      session: session,
      notify: notify,
      navigate: setPage,
      retryTask: retryTask,
      reconcileTask: reconcileTask,
      cancelTask: cancelTask
    };
    var body = null;
    if (page === 'overview') body = /*#__PURE__*/React.createElement(OverviewPage, props);else if (page === 'ilink') body = /*#__PURE__*/React.createElement(IlinkPage, props);else if (page === 'sites') body = /*#__PURE__*/React.createElement(SitesPage, props);else if (page === 'pairing') body = /*#__PURE__*/React.createElement(PairingPage, props);else if (page === 'binding') body = /*#__PURE__*/React.createElement(BindingPage, props);else if (page === 'tasks') body = /*#__PURE__*/React.createElement(TasksPage, props);else if (page === 'users') body = /*#__PURE__*/React.createElement(UsersPage, props);else if (page === 'principals') body = /*#__PURE__*/React.createElement(PrincipalsPage, props);else if (page === 'audit') body = /*#__PURE__*/React.createElement(AuditPage, props);else if (page === 'diagnostics') body = /*#__PURE__*/React.createElement(DiagnosticsPage, props);else if (page === 'system') body = /*#__PURE__*/React.createElement(SystemPage, props);else if (page === 'settings') body = /*#__PURE__*/React.createElement(SettingsPage, props);
    var initial = (session.user && session.user.name ? session.user.name : 'A').slice(0, 1).toUpperCase();
    return /*#__PURE__*/React.createElement("div", {
      className: "shell"
    }, navOpen ? /*#__PURE__*/React.createElement("div", {
      className: "side-scrim",
      onClick: function () {
        setNavOpen(false);
      }
    }) : null, /*#__PURE__*/React.createElement("aside", {
      className: 'side' + (navOpen ? ' open' : '')
    }, /*#__PURE__*/React.createElement("div", {
      className: "side-head"
    }, /*#__PURE__*/React.createElement("span", {
      className: "mark"
    }, "W"), /*#__PURE__*/React.createElement("span", null, /*#__PURE__*/React.createElement("b", null, "WP Bot Assistant"), /*#__PURE__*/React.createElement("span", null, "Relay Console"))), /*#__PURE__*/React.createElement("nav", {
      className: "side-nav"
    }, NAV.map(function (group) {
      return /*#__PURE__*/React.createElement("div", {
        className: "nav-group",
        key: group.group
      }, /*#__PURE__*/React.createElement("div", {
        className: "nav-group-label"
      }, group.group), group.items.map(function (item) {
        return /*#__PURE__*/React.createElement("button", {
          key: item.id,
          className: 'nav-item' + (page === item.id ? ' active' : ''),
          onClick: function () {
            setPage(item.id);
            setNavOpen(false);
          }
        }, /*#__PURE__*/React.createElement(Icon, {
          name: item.icon,
          size: 14
        }), /*#__PURE__*/React.createElement("span", null, item.label));
      }));
    })), /*#__PURE__*/React.createElement("div", {
      className: "side-foot"
    }, /*#__PURE__*/React.createElement("span", {
      className: "avatar"
    }, initial), /*#__PURE__*/React.createElement("span", {
      className: "who"
    }, /*#__PURE__*/React.createElement("strong", null, session.user ? session.user.name : '-'), /*#__PURE__*/React.createElement("small", null, "uid ", session.user ? session.user.id : '-')), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u9000\u51FA\u767B\u5F55",
      onClick: logout
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "LogOut",
      size: 14
    })))), /*#__PURE__*/React.createElement("div", {
      className: "main"
    }, /*#__PURE__*/React.createElement("header", {
      className: "topbar"
    }, /*#__PURE__*/React.createElement("button", {
      className: "icon-btn menu-btn",
      title: "\u83DC\u5355",
      onClick: function () {
        setNavOpen(true);
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "Menu",
      size: 16
    })), /*#__PURE__*/React.createElement("h1", null, meta.title), /*#__PURE__*/React.createElement("span", {
      className: "crumb"
    }, meta.crumb), /*#__PURE__*/React.createElement("span", {
      className: "grow"
    }), /*#__PURE__*/React.createElement("span", {
      className: "chip expire"
    }, /*#__PURE__*/React.createElement("span", {
      className: "dot"
    }), session.expires_at ? '会话至 ' + session.expires_at : '会话有效'), /*#__PURE__*/React.createElement("button", {
      className: "icon-btn",
      title: "\u5237\u65B0\u5F53\u524D\u9875",
      onClick: function () {
        setRefreshKey(function (k) {
          return k + 1;
        });
      }
    }, /*#__PURE__*/React.createElement(Icon, {
      name: "RefreshCw",
      size: 14
    }))), /*#__PURE__*/React.createElement("div", {
      className: "content"
    }, /*#__PURE__*/React.createElement("div", {
      className: "page-head"
    }, /*#__PURE__*/React.createElement("div", {
      className: "txt"
    }, /*#__PURE__*/React.createElement("h2", null, meta.title), /*#__PURE__*/React.createElement("p", null, meta.desc))), /*#__PURE__*/React.createElement("div", {
      key: page + ':' + refreshKey
    }, body))), toast ? /*#__PURE__*/React.createElement(Toast, {
      toast: toast
    }) : null);
  }
  function Toast(props) {
    var bad = props.toast.tone === 'bad';
    return /*#__PURE__*/React.createElement("div", {
      className: 'toast' + (bad ? ' bad' : '')
    }, /*#__PURE__*/React.createElement(Icon, {
      name: bad ? 'AlertCircle' : 'CheckCircle2',
      size: 15
    }), /*#__PURE__*/React.createElement("span", null, props.toast.message));
  }

  /* ================= 错误兜底（生产级：出错不白屏） ================= */
  class ErrorBoundary extends React.Component {
    constructor(props) {
      super(props);
      this.state = {
        error: null
      };
    }
    static getDerivedStateFromError(error) {
      return {
        error: error
      };
    }
    render() {
      if (this.state.error) {
        return /*#__PURE__*/React.createElement("div", {
          style: {
            padding: 24,
            fontFamily: 'monospace',
            fontSize: 12,
            color: '#e5534b',
            background: '#121212',
            minHeight: '100vh'
          }
        }, /*#__PURE__*/React.createElement("h2", {
          style: {
            color: '#e9e8e5'
          }
        }, "\u7BA1\u7406\u53F0\u6E32\u67D3\u51FA\u9519"), /*#__PURE__*/React.createElement("p", null, String(this.state.error && this.state.error.message || this.state.error)), /*#__PURE__*/React.createElement("pre", {
          style: {
            whiteSpace: 'pre-wrap',
            color: '#b6b5b0'
          }
        }, String(this.state.error && this.state.error.stack || '')), /*#__PURE__*/React.createElement("button", {
          onClick: function () {
            location.reload();
          }
        }, "\u5237\u65B0\u9875\u9762"));
      }
      return this.props.children;
    }
  }
  window.addEventListener('error', function (event) {
    var root = document.getElementById('root');
    if (!root || root.childElementCount > 0) return;
    root.innerHTML = '<div style="padding:24px;font-family:monospace;font-size:12px;color:#e5534b">' + '<h2 style="color:#e9e8e5">管理台脚本错误</h2><pre style="white-space:pre-wrap">' + String(event.error && event.error.stack || event.message || 'unknown error').replace(/</g, '&lt;') + '</pre></div>';
  });
  ReactDOM.createRoot(document.getElementById('root')).render(/*#__PURE__*/React.createElement(ErrorBoundary, null, /*#__PURE__*/React.createElement(App, null)));
})();
(function () {
  if (!window.React || !window.ReactDOM) {
    document.getElementById('root').innerHTML =
      '<div class="boot">页面依赖加载失败。<br><span style="font-size:11px">本页通过 jsDelivr 加载 React / Babel / Lucide，请确认服务器能访问外网，<br>或把这些文件下载到本地后改为相对路径引用。</span></div>';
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
      headers: Object.assign({ 'Content-Type': 'application/json' }, CSRF ? { 'X-CSRF-Token': CSRF } : {}),
      body: body ? JSON.stringify(body) : undefined
    });
    var payload = await res.json().catch(function () { return {}; });
    if (!res.ok) {
      var err = payload && payload.error;
      throw new Error(err ? err.code + '：' + err.message : 'HTTP ' + res.status);
    }
    return payload;
  }

  var GET = {
    session: function () { return api('/admin/api/session'); },
    ilink: function () { return api('/admin/api/ilink/status'); },
    sites: function () { return api('/admin/api/sites'); },
    settings: function () { return api('/admin/api/settings'); },
    tasks: function () { return api('/admin/api/tasks'); },
    users: function () { return api('/admin/api/users'); },
    principals: function () { return api('/admin/api/principals'); },
    audit: function () { return api('/admin/api/audit'); },
    logs: function () { return api('/admin/api/logs'); },
    timings: function () { return api('/admin/api/timings'); },
    system: function () { return api('/admin/api/system'); }
  };

  /* ================= 图标 ================= */
  var ICONS = (window.lucide && window.lucide.icons) || {};
  // Lucide 图标数据结构：[tag, attrs, children[[tag, attrs], ...]]
  var FALLBACK_NODE = ['svg', {}, [['circle', { cx: '12', cy: '12', r: '9' }]]];

  function iconChildren(node) {
    var kids = (node && node[2]) || [];
    var out = [];
    for (var i = 0; i < kids.length; i++) {
      var child = kids[i];
      if (!Array.isArray(child) || typeof child[0] !== 'string') continue;
      out.push(React.createElement(child[0], Object.assign({ key: i }, child[1] || {})));
    }
    return out;
  }

  function formatDuration(seconds) {
    var total = Math.max(0, Math.floor(Number(seconds) || 0));
    var days = Math.floor(total / 86400);
    var hours = Math.floor((total % 86400) / 3600);
    var minutes = Math.floor((total % 3600) / 60);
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
      active: 'ok', enabled: 'ok', success: 'ok', running: 'ok', ok: 'ok',
      pending: 'warn', queued: 'warn', processing: 'warn', needs_reconciliation: 'warn', cancelled: 'warn', warn: 'warn',
      failed: 'bad', error: 'bad', expired: 'bad', revoked: 'bad', bad: 'bad',
      disabled: 'dim', unknown: 'dim'
    };
    var key = MAP[String(props.status || '').toLowerCase()] || 'dim';
    return <span className={'badge badge-' + key}>{props.children || props.status}</span>;
  }

  function StatusDot(props) {
    return <span className={'dot ' + (props.tone || 'off')} />;
  }

  

  function Empty(props) {
    return (
      <div className="empty">
        <Icon name={props.icon || 'Inbox'} size={22} />
        <p>{props.text || '暂无数据'}</p>
        {props.action}
      </div>
    );
  }

  function Skeleton(props) {
    var rows = [];
    for (var i = 0; i < (props.rows || 4); i++) {
      rows.push(<div key={i} className="sk" style={{ height: 14, marginBottom: 10, width: (100 - i * 7) + '%' }} />);
    }
    return <div style={{ padding: '14px 2px' }}>{rows}</div>;
  }

  function Modal(props) {
    useEffect(function () {
      function onKey(e) { if (e.key === 'Escape' && props.onClose) props.onClose(); }
      document.addEventListener('keydown', onKey);
      return function () { document.removeEventListener('keydown', onKey); };
    }, []);
    return (
      <div className="overlay" onMouseDown={function (e) { if (e.target === e.currentTarget && props.onClose) props.onClose(); }}>
        <div className="modal" role="dialog" aria-modal="true">
          <div className="modal-head">
            <Icon name={props.icon || 'Info'} size={14} />
            <h3>{props.title}</h3>
            <button className="icon-btn" onClick={props.onClose} title="关闭"><Icon name="X" size={14} /></button>
          </div>
          <div className="modal-body">{props.children}</div>
          {props.footer ? <div className="modal-foot">{props.footer}</div> : null}
        </div>
      </div>
    );
  }

  function useResource(loader, deps) {
    var [state, setState] = useState({ loading: true, data: null, error: null });
    var ref = useRef(loader);
    ref.current = loader;
    var reload = useCallback(async function () {
      setState(function (s) { return { loading: true, data: s.data, error: null }; });
      try {
        var data = await ref.current();
        setState({ loading: false, data: data, error: null });
      } catch (e) {
        setState({ loading: false, data: null, error: e.message });
      }
    }, []);
    useEffect(function () { reload(); }, (deps || []).concat([reload]));
    return { loading: state.loading, data: state.data, error: state.error, reload: reload };
  }

  /* ================= 导航 ================= */
  var NAV = [
    { group: '总览', items: [{ id: 'overview', label: '总览', icon: 'LayoutDashboard' }] },
    { group: '连接', items: [
      { id: 'ilink', label: '微信连接', icon: 'QrCode' },
      { id: 'sites', label: 'WordPress 站点', icon: 'Globe' },
      { id: 'pairing', label: '站点配对', icon: 'PlugZap' },
      { id: 'binding', label: '微信绑定', icon: 'KeyRound' }
    ] },
    { group: '用户与权限', items: [
      { id: 'users', label: '用户', icon: 'Users' },
      { id: 'principals', label: '微信身份', icon: 'Fingerprint' },
      { id: 'audit', label: '审计日志', icon: 'ScrollText' }
    ] },
    { group: '运行', items: [
      { id: 'tasks', label: '任务记录', icon: 'ListChecks' },
      { id: 'diagnostics', label: '日志与诊断', icon: 'Activity' }
    ] },
    { group: '系统', items: [
      { id: 'system', label: '系统信息', icon: 'Info' },
      { id: 'settings', label: '系统设置', icon: 'Sliders' }
    ] }
  ];

  var PAGE_META = {
    overview: { title: '总览', crumb: '控制台', desc: '通道、站点与任务的实时状态' },
    ilink: { title: '微信连接', crumb: '连接', desc: '扫码登录、启停微信通道；凭据保存在 /data/ilink/token.json（0600）' },
    sites: { title: 'WordPress 站点', crumb: '连接', desc: '管理接入 Relay 的 WordPress 站点，检查连通性与插件版本' },
    pairing: { title: '站点配对', crumb: '连接', desc: '一次性配对字符串，10 分钟内有效、用完即焚' },
    binding: { title: '微信绑定', crumb: '连接', desc: '为管理员账号绑定微信身份，绑定码 10 分钟有效' },
    users: { title: '用户', crumb: '用户与权限', desc: 'Relay 账号列表' },
    principals: { title: '微信身份', crumb: '用户与权限', desc: '已绑定的微信外部身份，可随时解绑' },
    audit: { title: '审计日志', crumb: '用户与权限', desc: '最近的管理与业务操作记录' },
    tasks: { title: '任务记录', crumb: '运行', desc: '异步任务执行情况，失败任务可重新入队' },
    diagnostics: { title: '日志与诊断', crumb: '运行', desc: '运行日志与消息耗时并排查看，定位模型或 WordPress 调用瓶颈' },
    system: { title: '系统信息', crumb: '系统', desc: 'Relay / Go / 数据库版本、运行时长、站点与 AI 概要' },
    settings: { title: '系统设置', crumb: '系统', desc: '保存后新请求立即生效；监听地址、密钥等系统项仍需重启' }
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
        var payload = await api('/admin/api/login', { username: username.trim(), password: password });
        setPassword('');
        props.onLogin(payload);
      } catch (err) {
        setMsg(err.message);
      }
      setBusy(false);
    }

    return (
      <div className="login">
        <form className="login-card card" onSubmit={submit}>
          <div className="brand">
            <span className="mark">W</span>
            <span>
              <b>WP Bot Assistant</b>
              <span>Relay Console</span>
            </span>
          </div>
          <div className="field">
            <label>用户名</label>
            <input type="text" autoComplete="username" value={username} placeholder="站长"
              onChange={function (e) { setUsername(e.target.value); }} />
          </div>
          <div className="field">
            <label>口令</label>
            <input type="password" autoComplete="current-password" value={password} placeholder="至少 12 位"
              onChange={function (e) { setPassword(e.target.value); }} />
          </div>
          <button className="btn btn-primary" style={{ width: '100%', height: 34 }} disabled={busy || !username || !password}>
            <Icon name={busy ? 'Loader' : 'LogIn'} size={14} />
            {busy ? '正在登录…' : '登录'}
          </button>
          {msg ? <div className="login-err">{msg}</div> : null}
          {props.notice ? <div className="login-err">{props.notice}</div> : null}
          {props.hasCredential === false ? (
            <div className="login-foot">
              尚未设置管理口令：请先运行安装向导，或执行<br />
              <code>wpbot-relay admin set-password --user-id 1</code>
            </div>
          ) : (
            <div className="login-foot">管理台仅建议在本机 / 内网访问，或置于 HTTPS 反向代理之后。</div>
          )}
        </form>
      </div>
    );
  }

  /* ================= 总览 ================= */
  function OverviewPage(props) {
    var ilink = useResource(GET.ilink, []);
    var sites = useResource(GET.sites, []);
    var tasks = useResource(GET.tasks, []);
    var users = useResource(GET.users, []);
    var logs = useResource(GET.logs, []);
    var settings = useResource(GET.settings, []);

    var siteList = (sites.data && sites.data.sites) || [];
    var taskList = (tasks.data && tasks.data.tasks) || [];
    var userList = (users.data && users.data.users) || [];
    var logList = (logs.data && logs.data.logs) || [];
    var s = ilink.data || {};

    var activeSites = siteList.filter(function (x) { return x.status === 'active'; }).length;
    var failedTasks = taskList.filter(function (x) {
      return ['failed', 'cancelled', 'needs_reconciliation'].indexOf(x.status) >= 0;
    });
    var alarms = logList.filter(function (x) { return x.level === 'ERROR' || x.level === 'WARN'; }).slice(0, 6);

    return (
      <div>
        <div className="grid c4" style={{ marginBottom: 14 }}>
          <div className={'stat' + (s.running ? '' : ' warn')}>
            <div className="lab"><Icon name="Radio" size={12} /> 微信通道</div>
            <div className="val">{ilink.loading ? '—' : (s.running ? '运行中' : '已停止')}</div>
            <div className="sub">{s.credential_exists ? '凭据已保存' : '尚未扫码登录'}</div>
          </div>
          <div className={'stat' + (((settings.data && settings.data.values && settings.data.values['ai.enabled']) === 'true' || (settings.data && settings.data.values && settings.data.values['ai.enabled']) === true) ? '' : ' warn')}>
            <div className="lab"><Icon name="Sparkles" size={12} /> AI</div>
            <div className="val">{settings.loading ? '—' : (((settings.data && settings.data.values || {})['ai.enabled'] === 'true' || ((settings.data && settings.data.values || {})['ai.enabled'] === true)) ? '已启用' : '未启用')}</div>
            <div className="sub">{String(((settings.data && settings.data.values) || {})['ai.model'] || '未配置模型').slice(0, 28)}</div>
          </div>
          <div className="stat">
            <div className="lab"><Icon name="Globe" size={12} /> 站点</div>
            <div className="val">{sites.loading ? '—' : siteList.length}</div>
            <div className="sub">{activeSites} 个启用中</div>
          </div>
          <div className={'stat' + (failedTasks.length ? ' bad' : '')}>
            <div className="lab"><Icon name="ListChecks" size={12} /> 待处理任务</div>
            <div className="val">{tasks.loading ? '—' : failedTasks.length}</div>
            <div className="sub">共 {taskList.length} 条记录</div>
          </div>
          <div className="stat">
            <div className="lab"><Icon name="Users" size={12} /> 用户</div>
            <div className="val">{users.loading ? '—' : userList.length}</div>
            <div className="sub">{props.session.user ? props.session.user.name : '-'}</div>
          </div>
        </div>

        <div className="grid split">
          <div>
            <div className="card">
              <div className="card-head">
                <Icon name="Radio" size={14} />
                <h3>通道状态</h3>
                <span className="grow" />
                <button className="btn btn-ghost" onClick={function () { props.navigate('ilink'); }}>
                  管理 <Icon name="ChevronRight" size={13} />
                </button>
              </div>
              {ilink.error ? <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{ilink.error}</div> : (
                <div className="status-strip">
                  <StatusDot tone={s.running ? 'on' : 'off'} />
                  <span className="kv">通道 <b>{s.running ? '运行中' : '已停止'}</b></span>
                  <span className="sep" />
                  <span className="kv">凭据 <b>{s.credential_exists ? '已保存' : '未登录'}</b></span>
                  <span className="sep" />
                  <span className="kv">{s.credential_expired ? <Badge status="expired">会话过期</Badge> : <Badge status="active">有效</Badge>}</span>
                </div>
              )}
              {s.credential_expired ? (
                <div className="banner banner-bad" style={{ marginTop: 12 }}>
                  <Icon name="AlertTriangle" size={14} />
                  <span><b>会话已过期，需要重新扫码。</b>先获取登录二维码完成扫码，再启动通道；重扫之前反复点「启动通道」只会持续失败。</span>
                </div>
              ) : null}
              {s.last_error ? <div className="mono" style={{ marginTop: 10, color: '#a08a86' }}>最近错误：{s.last_error}</div> : null}
            </div>

            <div className="card">
              <div className="card-head">
                <Icon name="ListChecks" size={14} />
                <h3>失败任务</h3>
                <span className="grow" />
                <button className="btn btn-ghost" onClick={function () { props.navigate('tasks'); }}>
                  全部 <Icon name="ChevronRight" size={13} />
                </button>
              </div>
              {tasks.loading ? <Skeleton rows={3} /> : failedTasks.length === 0 ? (
                <Empty icon="CheckCircle2" text="没有待处理的失败任务" />
              ) : (
                <div className="tbl-wrap">
                  <table>
                    <thead><tr><th>ID</th><th>站点</th><th>动作</th><th>状态</th><th>错误码</th><th style={{ textAlign: 'right' }}>操作</th></tr></thead>
                    <tbody>
                      {failedTasks.slice(0, 5).map(function (t) {
                        var needsReconcile = t.status === 'needs_reconciliation';
                        return (
                          <tr key={t.id}>
                            <td className="mono">#{t.id}</td>
                            <td>{t.site_id}</td>
                            <td className="mono">{t.action}</td>
                            <td><Badge status={t.status} /></td>
                            <td className="mono">{t.last_error_code || '-'}</td>
                            <td>
                              <div className="cell-actions">
                                {needsReconcile ? (
                                  <button className="btn btn-ghost" onClick={function () { props.reconcileTask(t.id); }}>
                                    <Icon name="SearchCheck" size={13} /> 核对
                                  </button>
                                ) : (
                                  <button className="btn btn-ghost" onClick={function () { props.retryTask(t.id); }}>
                                    <Icon name="RotateCw" size={13} /> 重试
                                  </button>
                                )}
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>

          <div>
            <div className="card">
              <div className="card-head">
                <Icon name="AlertTriangle" size={14} />
                <h3>最近告警</h3>
                <span className="grow" />
                <button className="btn btn-ghost" onClick={function () { props.navigate('diagnostics'); }}>
                  日志 <Icon name="ChevronRight" size={13} />
                </button>
              </div>
              {logs.loading ? <Skeleton rows={4} /> : alarms.length === 0 ? (
                <Empty icon="ShieldCheck" text="近期没有 WARN / ERROR 日志" />
              ) : (
                <div style={{ display: 'grid', gap: 10 }}>
                  {alarms.map(function (item, i) {
                    return (
                      <div key={i} style={{ display: 'flex', gap: 9, alignItems: 'baseline' }}>
                        <span className={'lvl lvl-' + item.level} style={{ flex: 'none', width: 42 }}>{item.level}</span>
                        <span className="mono" style={{ flex: 1, color: 'var(--text-2)', fontFamily: 'var(--mono)', fontSize: 11, wordBreak: 'break-word' }}>
                          {item.message}
                          <span style={{ display: 'block', color: '#666560', fontSize: 10.5 }}>{item.ts}</span>
                        </span>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="card">
              <div className="card-head"><Icon name="Zap" size={14} /><h3>快捷操作</h3></div>
              <div style={{ display: 'grid', gap: 8 }}>
                <button className="btn" style={{ justifyContent: 'space-between' }} onClick={function () { props.navigate('pairing'); }}>
                  <span style={{ display: 'flex', alignItems: 'center', gap: 7 }}><Icon name="PlugZap" size={13} /> 生成 WordPress 配对字符串</span>
                  <Icon name="ChevronRight" size={13} />
                </button>
                <button className="btn" style={{ justifyContent: 'space-between' }} onClick={function () { props.navigate('binding'); }}>
                  <span style={{ display: 'flex', alignItems: 'center', gap: 7 }}><Icon name="KeyRound" size={13} /> 生成微信绑定码</span>
                  <Icon name="ChevronRight" size={13} />
                </button>
                <button className="btn" style={{ justifyContent: 'space-between' }} onClick={function () { props.navigate('ilink'); }}>
                  <span style={{ display: 'flex', alignItems: 'center', gap: 7 }}><Icon name="QrCode" size={13} /> 扫码登录微信通道</span>
                  <Icon name="ChevronRight" size={13} />
                </button>
                <button className="btn" style={{ justifyContent: 'space-between' }} onClick={function () { props.navigate('settings'); }}>
                  <span style={{ display: 'flex', alignItems: 'center', gap: 7 }}><Icon name="Sliders" size={13} /> 修改运行配置</span>
                  <Icon name="ChevronRight" size={13} />
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    );
  }

  /* ================= iLink ================= */
  function IlinkPage(props) {
    var res = useResource(GET.ilink, []);
    var [qr, setQr] = useState(null);
    var [qrStatus, setQrStatus] = useState('');
    var [busy, setBusy] = useState('');
    var pollRef = useRef(null);

    useEffect(function () {
      return function () { if (pollRef.current) clearTimeout(pollRef.current); };
    }, []);

    var s = res.data || {};

    async function run(name, fn) {
      setBusy(name);
      try { await fn(); } catch (e) { props.notify(e.message, 'bad'); }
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
        setQr({ sessionId: payload.session_id, scanUrl: payload.scan_url || '' });
        setQrStatus('等待扫码…');
        poll(payload.session_id);
      });
    }

    return (
      <div>
        <div className="grid split">
          <div className="card">
            <div className="card-head"><Icon name="Radio" size={14} /><h3>通道状态</h3>
              <span className="grow" />
              <button className="icon-btn" title="刷新" onClick={res.reload}><Icon name="RefreshCw" size={13} /></button>
            </div>
            {res.loading && !res.data ? <Skeleton rows={2} /> : res.error ? (
              <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
            ) : (
              <div>
                <div className="status-strip">
                  <StatusDot tone={s.running ? 'on' : 'off'} />
                  <span className="kv">通道 <b>{s.running ? '运行中' : '已停止'}</b></span>
                  <span className="sep" />
                  <span className="kv">凭据 <b>{s.credential_exists ? '已保存' : '未登录'}</b></span>
                  <span className="sep" />
                  <span className="kv">{s.credential_expired ? <Badge status="expired">会话过期</Badge> : <Badge status="active">可用</Badge>}</span>
                </div>
                {s.credential_expired ? (
                  <div className="banner banner-bad" style={{ marginTop: 12 }}>
                    <Icon name="AlertTriangle" size={14} />
                    <span><b>会话已过期，需要重新扫码。</b>点「获取登录二维码」重新扫码后再启动通道。</span>
                  </div>
                ) : null}
                {s.last_error ? <div className="mono" style={{ marginTop: 10 }}>最近错误：{s.last_error}</div> : null}
                <div style={{ display: 'flex', gap: 8, marginTop: 14, flexWrap: 'wrap' }}>
                  <button className="btn btn-primary" onClick={startChannel} disabled={busy === 'start'}>
                    <Icon name="Play" size={13} /> 启动通道
                  </button>
                  <button className="btn" onClick={stopChannel} disabled={busy === 'stop'}>
                    <Icon name="Square" size={12} /> 停止通道
                  </button>
                  <button className="btn" onClick={startLogin} disabled={busy === 'login'}>
                    <Icon name="QrCode" size={13} /> 获取登录二维码
                  </button>
                </div>
                <div className="card-note" style={{ marginTop: 12, marginBottom: 0 }}>
                  扫码后点「启动通道」即可收发，无需重启；设置 <code>ILINK_SDK</code> 后重启会自动启动通道。
                </div>
              </div>
            )}
          </div>

          <div className="card">
            <div className="card-head"><Icon name="QrCode" size={14} /><h3>扫码登录</h3></div>
            {!qr ? (
              <Empty icon="ScanLine" text="尚未发起登录，点左侧「获取登录二维码」" />
            ) : (
              <div className="qr-wrap">
                <div className="qr-box"><img src={'/admin/api/ilink/qr/' + encodeURIComponent(qr.sessionId)} alt="iLink 登录二维码" /></div>
                <div className="qr-meta">
                  <div style={{ color: 'var(--text-2)' }}>{qrStatus}</div>
                  <div style={{ marginTop: 8 }}>用微信扫码，完成后本页会自动更新状态。</div>
                  {qr.scanUrl ? (
                    <div style={{ marginTop: 8 }}>
                      <a href={qr.scanUrl} target="_blank" rel="noreferrer">二维码显示异常？在微信页面打开</a>
                    </div>
                  ) : null}
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    );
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

    var list = (res.data && res.data.sites) || [];
    var filtered = useMemo(function () {
      return list.filter(function (s) {
        if (status !== 'all' && s.status !== status) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(s.name || '').toLowerCase().indexOf(k) >= 0 ||
          String(s.url || '').toLowerCase().indexOf(k) >= 0 ||
          String(s.id).indexOf(k) >= 0 ||
          String(s.note || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, keyword, status]);

    async function doCheck(site) {
      try {
        var payload = await api('/admin/api/sites/' + site.id + '/check', {});
        props.notify('站点 ' + site.id + ' 检查完成：' + payload.site.status + ' / ' + (payload.site.plugin_version || '未识别版本'));
      } catch (e) { props.notify('检查失败：' + e.message, 'bad'); }
      res.reload();
    }

    async function doToggle(site) {
      try {
        await api('/admin/api/sites/' + site.id + '/status', { status: site.status === 'disabled' ? 'active' : 'disabled' });
        props.notify('站点 ' + site.id + ' 已' + (site.status === 'disabled' ? '启用' : '停用'));
      } catch (e) { props.notify('状态更新失败：' + e.message, 'bad'); }
      res.reload();
    }

    async function saveEdit() {
      if (!editing || !editing.name.trim()) return;
      setSaving(true);
      try {
        await api('/admin/api/sites/' + editing.id, { name: editing.name.trim(), note: editing.note }, 'PATCH');
        props.notify('站点 ' + editing.id + ' 已更新');
        setEditing(null);
        res.reload();
      } catch (e) { props.notify('更新失败：' + e.message, 'bad'); }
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

    return (
      <div>
        <div className="tbl-toolbar">
          <div className="search">
            <Icon name="Search" size={13} />
            <input type="text" placeholder="搜索名称 / 域名 / 备注" value={keyword}
              onChange={function (e) { setKeyword(e.target.value); }} />
          </div>
          <select style={{ width: 130 }} value={status} onChange={function (e) { setStatus(e.target.value); }}>
            <option value="all">全部状态</option>
            <option value="active">启用</option>
            <option value="disabled">停用</option>
          </select>
          <span className="grow" />
          <span className="count">{filtered.length} / {list.length} 个站点</span>
          <button className="btn" onClick={res.reload}><Icon name="RefreshCw" size={13} /> 刷新</button>
        </div>

        {res.loading && !res.data ? <div className="card"><Skeleton rows={5} /></div> : res.error ? (
          <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
        ) : list.length === 0 ? (
          <div className="card"><Empty icon="Globe" text="还没有站点：用「WordPress 配对」或在 CLI 中注册" /></div>
        ) : (
          <div className="tbl-wrap">
            <table>
              <thead>
                <tr>
                  <th style={{ width: 54 }}>ID</th><th>名称</th><th>URL</th><th style={{ width: 84 }}>状态</th>
                  <th style={{ width: 96 }}>插件</th><th>备注</th><th style={{ width: 150 }}>最近检查</th>
                  <th style={{ width: 132, textAlign: 'right' }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map(function (s) {
                  return (
                    <tr key={s.id}>
                      <td className="mono">{s.id}</td>
                      <td style={{ color: 'var(--text)', fontWeight: 500 }}>{s.name}</td>
                      <td className="mono" style={{ maxWidth: 260, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={s.url}>{s.url}</td>
                      <td><Badge status={s.status} /></td>
                      <td className="mono">{s.plugin_version || '-'}</td>
                      <td style={{ maxWidth: 180, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={s.note || ''}>{s.note || '-'}</td>
                      <td className="mono">{s.last_checked_at || '-'}</td>
                      <td>
                        <div className="cell-actions">
                          <button className="icon-btn" title="检查连通性" onClick={function () { doCheck(s); }}><Icon name="PlugZap" size={13} /></button>
                          <button className="icon-btn" title="编辑" onClick={function () { setEditing({ id: s.id, name: s.name, note: s.note || '', url: s.url }); }}><Icon name="Pencil" size={13} /></button>
                          <button className="icon-btn" title={s.status === 'disabled' ? '启用' : '停用'} onClick={function () { doToggle(s); }}>
                            <Icon name="Power" size={13} />
                          </button>
                          <button className="icon-btn danger" title="删除" onClick={function () { setRemoving(s); }}><Icon name="Trash2" size={13} /></button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
                {filtered.length === 0 ? (
                  <tr><td colSpan="8"><Empty icon="Search" text="没有匹配的站点" /></td></tr>
                ) : null}
              </tbody>
            </table>
          </div>
        )}

        {editing ? (
          <Modal title={'编辑站点 #' + editing.id} icon="Pencil" onClose={function () { setEditing(null); }}
            footer={
              <React.Fragment>
                <button className="btn" onClick={function () { setEditing(null); }}>取消</button>
                <button className="btn btn-primary" onClick={saveEdit} disabled={saving || !editing.name.trim()}>
                  <Icon name="Check" size={13} /> 保存
                </button>
              </React.Fragment>
            }>
            <div className="field">
              <label>站点 URL</label>
              <input type="text" value={editing.url} readOnly style={{ color: 'var(--muted)', fontFamily: 'var(--mono)', fontSize: 12 }} />
              <div className="help">URL 由配对流程写入，管理台不可修改。</div>
            </div>
            <div className="field">
              <label>站点名称</label>
              <input type="text" value={editing.name} autoFocus
                onChange={function (e) { setEditing(Object.assign({}, editing, { name: e.target.value })); }} />
            </div>
            <div className="field" style={{ marginBottom: 0 }}>
              <label>备注</label>
              <textarea rows="3" value={editing.note} placeholder="例如：主站 / 测试环境"
                onChange={function (e) { setEditing(Object.assign({}, editing, { note: e.target.value })); }} />
            </div>
          </Modal>
        ) : null}

        {removing ? (
          <Modal title={forceHint ? '强制删除站点' : '删除站点'} icon="Trash2"
            onClose={function () { setRemoving(null); setForceHint(false); }}
            footer={
              <React.Fragment>
                <button className="btn" onClick={function () { setRemoving(null); setForceHint(false); }}>取消</button>
                <button className="btn btn-danger" onClick={function () { confirmRemove(forceHint); }} disabled={saving}>
                  <Icon name="Trash2" size={13} /> {forceHint ? '强制删除并清理' : '确认删除'}
                </button>
              </React.Fragment>
            }>
            {forceHint ? (
              <div className="banner banner-bad">
                <Icon name="AlertTriangle" size={14} />
                <span>站点 <b>{removing.name}</b>（#{removing.id}）仍有任务或确认记录。强制删除会<b>一并清理该站点的任务、确认记录与事件</b>，不可撤销。适用于站点已失效、准备重新接入的场景。</span>
              </div>
            ) : (
              <div className="banner banner-warn">
                <Icon name="AlertTriangle" size={14} />
                <span>将删除站点 <b>{removing.name}</b>（#{removing.id}）及其关联凭据，此操作不可撤销。</span>
              </div>
            )}
          </Modal>
        ) : null}
      </div>
    );
  }

  /* ================= 配对 / 绑定 ================= */
  function PairingPage(props) {
    var [busy, setBusy] = useState(false);
    var [code, setCode] = useState('');
    var [expires, setExpires] = useState('');

    async function generate() {
      setBusy(true);
      try {
        var payload = await api('/admin/api/pairing-code', { ttl_seconds: 600 });
        setCode(payload.pairing_string);
        setExpires(payload.expires_at || '');
        props.notify('配对字符串已生成，10 分钟内有效');
      } catch (e) { props.notify('生成失败：' + e.message, 'bad'); }
      setBusy(false);
    }

    function copy() {
      if (!code) return;
      navigator.clipboard.writeText(code).then(function () { props.notify('已复制配对字符串'); },
        function () { props.notify('复制失败：浏览器未授权剪贴板', 'bad'); });
    }

    return (
      <div className="grid split">
        <div className="card">
          <div className="card-head"><Icon name="PlugZap" size={14} /><h3>生成配对字符串</h3></div>
          <div className="card-note">
            一次性字符串，粘贴到 WordPress 后台「设置 → WP Bot Assistant → 连接 Relay」。
            10 分钟内有效、单次使用；重新生成会使旧字符串立即失效。
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button className="btn btn-primary" onClick={generate} disabled={busy}>
              <Icon name="KeyRound" size={13} /> {busy ? '生成中…' : '生成'}
            </button>
            <button className="btn" onClick={copy} disabled={!code}><Icon name="Copy" size={13} /> 复制</button>
          </div>
          <div className="field" style={{ marginTop: 16, marginBottom: 0 }}>
            <label>配对字符串</label>
            <textarea rows="4" readOnly value={code} placeholder="生成后显示在这里"
              style={{ fontSize: 12, letterSpacing: '0.02em' }} />
            {expires ? <div className="help">有效期至 {expires}</div> : null}
          </div>
        </div>
        <div className="card">
          <div className="card-head"><Icon name="Info" size={14} /><h3>使用步骤</h3></div>
          <div className="kv-list" style={{ gridTemplateColumns: '22px 1fr', gap: '11px 10px' }}>
            <span className="mono" style={{ color: 'var(--accent)' }}>1</span><span style={{ fontFamily: 'inherit', fontSize: 12.5 }}>在 WordPress 安装并启用 WP Bot Assistant 插件</span>
            <span className="mono" style={{ color: 'var(--accent)' }}>2</span><span style={{ fontFamily: 'inherit', fontSize: 12.5 }}>进入「设置 → WP Bot Assistant → 连接 Relay」</span>
            <span className="mono" style={{ color: 'var(--accent)' }}>3</span><span style={{ fontFamily: 'inherit', fontSize: 12.5 }}>粘贴配对字符串，保存后站点出现在「站点列表」</span>
            <span className="mono" style={{ color: 'var(--accent)' }}>4</span><span style={{ fontFamily: 'inherit', fontSize: 12.5 }}>回到站点列表点「检查」确认插件握手成功</span>
          </div>
          <div className="banner banner-info" style={{ marginTop: 16 }}>
            <Icon name="ShieldCheck" size={14} />
            <span>配对字符串等价于站点注册凭据，请通过安全信道传递，不要贴在公开渠道。</span>
          </div>
        </div>
      </div>
    );
  }

  function BindingPage(props) {
    var [busy, setBusy] = useState(false);
    var [code, setCode] = useState('');
    var [instruction, setInstruction] = useState('');
    var [expires, setExpires] = useState('');

    async function generate() {
      setBusy(true);
      try {
        var payload = await api('/admin/api/binding-code', { ttl_seconds: 600 });
        setCode(payload.binding_code);
        setInstruction(payload.instruction || '');
        setExpires(payload.expires_at || '');
        props.notify('绑定码已生成：' + payload.binding_code);
      } catch (e) { props.notify('生成失败：' + e.message, 'bad'); }
      setBusy(false);
    }

    function copy() {
      if (!code) return;
      navigator.clipboard.writeText(code).then(function () { props.notify('已复制绑定码'); },
        function () { props.notify('复制失败：浏览器未授权剪贴板', 'bad'); });
    }

    return (
      <div className="grid split">
        <div className="card">
          <div className="card-head"><Icon name="KeyRound" size={14} /><h3>生成绑定码</h3></div>
          <div className="card-note">
            微信提示「尚未绑定」时生成一次绑定码，随后在微信里发送「绑定 XXXX-XXXX」。
            默认绑定当前管理员（user_id {props.session.user ? props.session.user.id : '-'}）。
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button className="btn btn-primary" onClick={generate} disabled={busy}>
              <Icon name="KeyRound" size={13} /> {busy ? '生成中…' : '生成绑定码'}
            </button>
            <button className="btn" onClick={copy} disabled={!code}><Icon name="Copy" size={13} /> 复制</button>
          </div>
          {code ? (
            <div style={{ marginTop: 16 }}>
              <div className="code-block">{code}</div>
              <div className="mono" style={{ marginTop: 8, lineHeight: 1.7 }}>
                {instruction}
                {expires ? <span style={{ display: 'block' }}>有效期至 {expires}，一次有效</span> : null}
              </div>
            </div>
          ) : null}
        </div>
        <div className="card">
          <div className="card-head"><Icon name="Info" size={14} /><h3>说明</h3></div>
          <div className="kv-list">
            <dt>有效期</dt><dd>10 分钟</dd>
            <dt>使用次数</dt><dd>单次</dd>
            <dt>重新生成</dt><dd>旧码立即失效</dd>
            <dt>生效范围</dt><dd>当前管理员账号</dd>
          </div>
          <div className="banner banner-warn" style={{ marginTop: 16 }}>
            <Icon name="AlertTriangle" size={14} />
            <span>绑定码泄露等于把账号交给对方，生成后请勿截图外发。</span>
          </div>
        </div>
      </div>
    );
  }

  /* ================= 任务 ================= */
  function TasksPage(props) {
    var res = useResource(GET.tasks, []);
    var [status, setStatus] = useState('all');
    var [keyword, setKeyword] = useState('');

    var list = (res.data && res.data.tasks) || [];
    var filtered = useMemo(function () {
      return list.filter(function (t) {
        if (status !== 'all' && t.status !== status) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(t.action || '').toLowerCase().indexOf(k) >= 0 ||
          String(t.id).indexOf(k) >= 0 || String(t.site_id).indexOf(k) >= 0 ||
          String(t.last_error_code || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, status, keyword]);

    var statuses = ['all', 'queued', 'processing', 'pending', 'failed', 'cancelled', 'needs_reconciliation'];

    return (
      <div>
        <div className="tbl-toolbar">
          <div className="search">
            <Icon name="Search" size={13} />
            <input type="text" placeholder="搜索 ID / 动作 / 错误码" value={keyword}
              onChange={function (e) { setKeyword(e.target.value); }} />
          </div>
          <select style={{ width: 170 }} value={status} onChange={function (e) { setStatus(e.target.value); }}>
            {statuses.map(function (s) { return <option key={s} value={s}>{s === 'all' ? '全部状态' : s}</option>; })}
          </select>
          <span className="grow" />
          <span className="count">{filtered.length} / {list.length} 条</span>
          <button className="btn" onClick={res.reload}><Icon name="RefreshCw" size={13} /> 刷新</button>
        </div>

        {res.loading && !res.data ? <div className="card"><Skeleton rows={5} /></div> : res.error ? (
          <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
        ) : (
          <div className="tbl-wrap">
            <table>
              <thead>
                <tr>
                  <th style={{ width: 60 }}>ID</th><th style={{ width: 70 }}>站点</th><th>动作</th>
                  <th style={{ width: 150 }}>状态</th><th style={{ width: 80 }}>尝试</th>
                  <th>错误</th><th style={{ width: 150 }}>步骤</th><th style={{ width: 170 }}>更新时间</th>
                  <th style={{ width: 92, textAlign: 'right' }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map(function (t) {
                  var retryable = ['failed', 'cancelled'].indexOf(t.status) >= 0;
                  var reconcilable = t.status === 'needs_reconciliation';
                  return (
                    <tr key={t.id}>
                      <td className="mono">#{t.id}</td>
                      <td className="mono">{t.site_id}</td>
                      <td className="mono" style={{ color: 'var(--text-2)' }}>{t.action}</td>
                      <td><Badge status={t.status} /></td>
                      <td className="mono">{t.attempt_count}/{t.max_attempts}</td>
                      <td className="mono">{t.last_error_code || '-'}</td>
                      <td className="mono" title={(t.steps || []).map(function (s) { return s.step_no + '.' + s.type + ' ' + s.status; }).join('\n')}>
                        {(t.steps && t.steps.length)
                          ? (t.failed_step ? ('失败于 ' + t.failed_step) : (t.steps.filter(function (s) { return s.status === 'succeeded'; }).length + '/' + t.steps.length))
                          : '-'}
                      </td>
                      <td className="mono">{t.updated_at}</td>
                      <td>
                        <div className="cell-actions">
                          {['queued', 'retry_wait'].indexOf(t.status) >= 0 ? (
                            <button className="btn btn-ghost" onClick={function () { props.cancelTask(t.id); }}>
                              <Icon name="Ban" size={13} /> 取消
                            </button>
                          ) : null}
                          {retryable ? (
                            <button className="btn btn-ghost" onClick={function () { props.retryTask(t.id); }}>
                              <Icon name="RotateCw" size={13} /> 重试
                            </button>
                          ) : null}
                          {reconcilable ? (
                            <button className="btn btn-ghost" onClick={function () { props.reconcileTask(t.id); }}
                              title="查询 WordPress 真实状态，不会重新执行">
                              <Icon name="SearchCheck" size={13} /> 核对
                            </button>
                          ) : null}
                          {!retryable && !reconcilable ? <span className="mono">—</span> : null}
                        </div>
                      </td>
                    </tr>
                  );
                })}
                {filtered.length === 0 ? <tr><td colSpan="9"><Empty icon="ListChecks" text={list.length ? '没有匹配的任务' : '还没有任务'} /></td></tr> : null}
              </tbody>
            </table>
          </div>
        )}
      </div>
    );
  }

  /* ================= 用户 / 身份 / 审计 ================= */
  function UsersPage(props) {
    var res = useResource(GET.users, []);
    var list = (res.data && res.data.users) || [];
    var [busyId, setBusyId] = useState(null);
    var [prefsUser, setPrefsUser] = useState(null);
    var [prefsForm, setPrefsForm] = useState({ default_post_status: 'draft', default_language: 'zh-CN', writing_style: '' });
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
      } catch (e) { props.notify('保存失败：' + e.message, 'bad'); }
      setPrefsSaving(false);
    }

    async function toggleAuto(u) {
      setBusyId(u.id);
      try {
        await api('/admin/api/users/' + u.id, { auto_confirm: !u.auto_confirm }, 'PATCH');
        props.notify('已' + (u.auto_confirm ? '关闭' : '开启') + '「' + u.display_name + '」的自动确认');
        res.reload();
      } catch (e) { props.notify('保存失败：' + e.message, 'bad'); }
      setBusyId(null);
    }
    return (
      <div>
        <div className="tbl-toolbar">
          <span className="grow" />
          <span className="count">{list.length} 个用户</span>
          <button className="btn" onClick={res.reload}><Icon name="RefreshCw" size={13} /> 刷新</button>
        </div>
        {res.loading && !res.data ? <div className="card"><Skeleton rows={4} /></div> : res.error ? (
          <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
        ) : list.length === 0 ? <div className="card"><Empty icon="Users" text="还没有用户" /></div> : (
          <div className="tbl-wrap">
            <table>
              <thead><tr><th style={{ width: 70 }}>ID</th><th>显示名</th><th style={{ width: 110 }}>状态</th><th style={{ width: 190 }}>创建时间</th><th style={{ width: 220 }}>自动确认 / 偏好</th></tr></thead>
              <tbody>
                {list.map(function (u) {
                  return (
                    <tr key={u.id}>
                      <td className="mono">{u.id}</td>
                      <td style={{ color: 'var(--text)' }}>{u.display_name}</td>
                      <td><Badge status={u.status} /></td>
                      <td className="mono">{u.created_at}</td>
                      <td>
                        <div className="cell-actions">
                          <button className={'btn ' + (u.auto_confirm ? 'btn-primary' : '')}
                            disabled={busyId === u.id} onClick={function () { toggleAuto(u); }}
                            title="开启后该用户的发布/删除/审核等高风险操作会直接执行，不再要求确认码">
                            {u.auto_confirm ? '已开启' : '未开启'}
                          </button>
                          <button className="btn btn-ghost" onClick={function () { openPrefs(u); }} title="默认文章状态 / 语言 / 写作风格">
                            <Icon name="Settings2" size={13} /> 偏好
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {prefsUser ? (
          <Modal title={'内容偏好 · ' + prefsUser.display_name} icon="Settings2"
            onClose={function () { setPrefsUser(null); }}
            footer={
              <React.Fragment>
                <button className="btn" onClick={function () { setPrefsUser(null); }}>取消</button>
                <button className="btn btn-primary" onClick={savePrefs} disabled={prefsSaving}>保存</button>
              </React.Fragment>
            }>
            <div className="field">
              <label>默认文章状态</label>
              <select value={prefsForm.default_post_status}
                onChange={function (e) { setPrefsForm({ default_post_status: e.target.value, default_language: prefsForm.default_language, writing_style: prefsForm.writing_style }); }}>
                <option value="draft">草稿（draft）</option>
                <option value="pending">待审（pending）</option>
              </select>
            </div>
            <div className="field">
              <label>默认语言</label>
              <input type="text" value={prefsForm.default_language} placeholder="zh-CN"
                onChange={function (e) { setPrefsForm({ default_post_status: prefsForm.default_post_status, default_language: e.target.value, writing_style: prefsForm.writing_style }); }} />
            </div>
            <div className="field">
              <label>写作风格</label>
              <input type="text" value={prefsForm.writing_style} placeholder="例如：简洁、口语化"
                onChange={function (e) { setPrefsForm({ default_post_status: prefsForm.default_post_status, default_language: prefsForm.default_language, writing_style: e.target.value }); }} />
            </div>
            <p className="help">默认状态只支持草稿/待审；写作风格会注入 AI 提示。</p>
          </Modal>
        ) : null}
      </div>
    );
  }

  function PrincipalsPage(props) {
    var res = useResource(GET.principals, []);
    var [removing, setRemoving] = useState(null);
    var [busy, setBusy] = useState(false);
    var list = (res.data && res.data.principals) || [];

    async function revoke() {
      if (!removing) return;
      setBusy(true);
      try {
        await api('/admin/api/principals/' + removing.id + '/revoke', {});
        props.notify('已解绑身份 ' + removing.id);
        setRemoving(null);
        res.reload();
      } catch (e) { props.notify('解绑失败：' + e.message, 'bad'); }
      setBusy(false);
    }

    return (
      <div>
        <div className="tbl-toolbar">
          <span className="grow" />
          <span className="count">{list.length} 个身份</span>
          <button className="btn" onClick={res.reload}><Icon name="RefreshCw" size={13} /> 刷新</button>
        </div>
        {res.loading && !res.data ? <div className="card"><Skeleton rows={4} /></div> : res.error ? (
          <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
        ) : list.length === 0 ? <div className="card"><Empty icon="Fingerprint" text="还没有绑定微信身份" /></div> : (
          <div className="tbl-wrap">
            <table>
              <thead>
                <tr>
                  <th style={{ width: 60 }}>ID</th><th>用户</th><th>微信外部 ID</th>
                  <th style={{ width: 110 }}>状态</th><th style={{ width: 190 }}>绑定时间</th>
                  <th style={{ width: 92, textAlign: 'right' }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {list.map(function (p) {
                  return (
                    <tr key={p.id}>
                      <td className="mono">{p.id}</td>
                      <td style={{ color: 'var(--text)' }}>{p.display_name}</td>
                      <td className="mono" style={{ wordBreak: 'break-all' }}>{p.external_user_id}</td>
                      <td><Badge status={p.status === 'active' ? 'active' : 'disabled'} /></td>
                      <td className="mono">{p.bound_at || '-'}</td>
                      <td>
                        <div className="cell-actions">
                          {p.status === 'active' ? (
                            <button className="icon-btn danger" title="解绑" onClick={function () { setRemoving(p); }}><Icon name="Unlink" size={13} /></button>
                          ) : <span className="mono">—</span>}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {removing ? (
          <Modal title="解绑微信身份" icon="Unlink" onClose={function () { setRemoving(null); }}
            footer={
              <React.Fragment>
                <button className="btn" onClick={function () { setRemoving(null); }}>取消</button>
                <button className="btn btn-danger" onClick={revoke} disabled={busy}><Icon name="Unlink" size={13} /> 确认解绑</button>
              </React.Fragment>
            }>
            <div className="banner banner-warn">
              <Icon name="AlertTriangle" size={14} />
              <span>解绑 <b>{removing.display_name}</b> 后，该微信将立即失去访问权限，需要重新生成绑定码才能恢复。</span>
            </div>
          </Modal>
        ) : null}
      </div>
    );
  }

  function AuditPage() {
    var res = useResource(GET.audit, []);
    var [keyword, setKeyword] = useState('');
    var list = (res.data && res.data.audit) || [];
    var filtered = useMemo(function () {
      if (!keyword) return list;
      var k = keyword.toLowerCase();
      return list.filter(function (r) {
        return String(r.event_type || '').toLowerCase().indexOf(k) >= 0 ||
          String(r.actor_type || '').toLowerCase().indexOf(k) >= 0 ||
          String(r.error_code || '').toLowerCase().indexOf(k) >= 0;
      });
    }, [list, keyword]);

    return (
      <div>
        <div className="tbl-toolbar">
          <div className="search">
            <Icon name="Search" size={13} />
            <input type="text" placeholder="搜索事件 / 主体 / 错误码" value={keyword}
              onChange={function (e) { setKeyword(e.target.value); }} />
          </div>
          <span className="grow" />
          <span className="count">{filtered.length} / {list.length} 条</span>
          <button className="btn" onClick={res.reload}><Icon name="RefreshCw" size={13} /> 刷新</button>
        </div>
        {res.loading && !res.data ? <div className="card"><Skeleton rows={5} /></div> : res.error ? (
          <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>
        ) : (
          <div className="tbl-wrap">
            <table>
              <thead>
                <tr>
                  <th style={{ width: 190 }}>时间</th><th>事件</th><th style={{ width: 150 }}>主体</th>
                  <th style={{ width: 100 }}>结果</th><th style={{ width: 150 }}>错误码</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map(function (r, i) {
                  return (
                    <tr key={i}>
                      <td className="mono">{r.created_at}</td>
                      <td className="mono" style={{ color: 'var(--text-2)' }}>{r.event_type}</td>
                      <td className="mono">{r.actor_type}{r.actor_id ? '#' + r.actor_id : ''}</td>
                      <td><Badge status={r.result === 'success' ? 'active' : 'error'}>{r.result}</Badge></td>
                      <td className="mono">{r.error_code || '-'}</td>
                    </tr>
                  );
                })}
                {filtered.length === 0 ? <tr><td colSpan="5"><Empty icon="ScrollText" text="没有匹配的审计记录" /></td></tr> : null}
              </tbody>
            </table>
          </div>
        )}
      </div>
    );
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
      timerRef.current = setInterval(function () { logs.reload(); }, 3000);
      return function () { clearInterval(timerRef.current); };
    }, [live]);

    var timingList = (timings.data && timings.data.timings) || [];
    var stats = useMemo(function () {
      if (!timingList.length) return null;
      var total = 0, max = 0;
      timingList.forEach(function (t) {
        var d = Number(t.duration_ms) || 0;
        total += d;
        if (d > max) max = d;
      });
      return { avg: Math.round(total / timingList.length), max: max, count: timingList.length };
    }, [timingList]);

    var filtered = useMemo(function () {
      return store.filter(function (item) {
        if (level !== 'all' && item.level !== level) return false;
        if (!keyword) return true;
        var k = keyword.toLowerCase();
        return String(item.message || '').toLowerCase().indexOf(k) >= 0 ||
          (item.fields && JSON.stringify(item.fields).toLowerCase().indexOf(k) >= 0);
      });
    }, [store, level, keyword]);

    function lines() {
      return store.map(function (item) {
        var extra = '';
        if (item.fields) {
          extra = '  ' + Object.keys(item.fields).map(function (k) { return k + '=' + item.fields[k]; }).join(' ');
        }
        return item.ts + '  ' + item.level + '  ' + item.message + extra;
      }).join('\n');
    }

    function copyLogs() {
      var text = lines();
      if (!text) { props.notify('暂无日志可复制', 'bad'); return; }
      navigator.clipboard.writeText(text).then(function () { props.notify('已复制 ' + store.length + ' 条日志'); },
        function () { props.notify('复制失败：浏览器未授权剪贴板', 'bad'); });
    }

    function downloadLogs() {
      var text = lines();
      if (!text) { props.notify('暂无日志可下载', 'bad'); return; }
      var blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
      var url = URL.createObjectURL(blob);
      var a = document.createElement('a');
      a.href = url;
      a.download = 'wpbot-relay-logs-' + new Date().toISOString().replace(/[:.]/g, '-') + '.txt';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    }

    return (
      <div className="grid split">
        <div className="card">
          <div className="card-head">
            <Icon name="Terminal" size={14} />
            <h3>运行日志</h3>
            <span className={'live' + (live ? ' on' : '')}><i />{live ? '每 3 秒刷新' : '已暂停'}</span>
            <span className="grow" />
            <button className="icon-btn" title={live ? '暂停自动刷新' : '恢复自动刷新'} onClick={function () { setLive(!live); }}>
              <Icon name={live ? 'Pause' : 'Play'} size={13} />
            </button>
            <button className="btn btn-ghost" title="导出最近 20 条入站消息的引用结构（JSON），用于排查引用不生效"
              onClick={function () { window.open('/admin/api/diagnostics/quote', '_blank'); }}>
              <Icon name="Download" size={13} /> 引用诊断
            </button>
            <button className="icon-btn" title="立即刷新" onClick={logs.reload}><Icon name="RefreshCw" size={13} /></button>
            <button className="icon-btn" title="复制全部" onClick={copyLogs}><Icon name="Copy" size={13} /></button>
            <button className="icon-btn" title="下载 .txt" onClick={downloadLogs}><Icon name="Download" size={13} /></button>
          </div>

          <div style={{ display: 'flex', gap: 8, marginBottom: 10, flexWrap: 'wrap' }}>
            <div className="search" style={{ flex: 1, minWidth: 150 }}>
              <Icon name="Search" size={13} />
              <input type="text" placeholder="过滤日志内容" value={keyword}
                onChange={function (e) { setKeyword(e.target.value); }} />
            </div>
            <select style={{ width: 110 }} value={level} onChange={function (e) { setLevel(e.target.value); }}>
              <option value="all">全部级别</option>
              <option value="INFO">INFO</option>
              <option value="WARN">WARN</option>
              <option value="ERROR">ERROR</option>
              <option value="DEBUG">DEBUG</option>
            </select>
            <span className="count" style={{ alignSelf: 'center' }}>{filtered.length} 条</span>
          </div>

          {logs.error ? <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{logs.error}</div> : null}

          <div className="log-box">
            {filtered.length === 0 ? <Empty icon="Terminal" text="暂无日志" /> : filtered.map(function (item, i) {
              var keys = item.fields ? Object.keys(item.fields) : [];
              return (
                <div key={i} className={'log-row ' + String(item.level).toLowerCase()}>
                  <span className="t">{item.ts}</span>
                  <span className={'lvl lvl-' + item.level}>{item.level}</span>
                  <span>
                    <div className="m">{item.message}</div>
                    {keys.length ? (
                      <div className="f">{keys.map(function (k) { return k + '=' + item.fields[k]; }).join('  ')}</div>
                    ) : null}
                  </span>
                </div>
              );
            })}
          </div>
        </div>

        <div>
          <div className="card">
            <div className="card-head">
              <Icon name="Gauge" size={14} />
              <h3>消息耗时</h3>
              <span className="grow" />
              <button className="icon-btn" title="刷新" onClick={timings.reload}><Icon name="RefreshCw" size={13} /></button>
            </div>
            <div className="card-note">最新 20 条；duration_ms 偏高说明卡在模型或 WordPress 调用。</div>
            {stats ? (
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3,1fr)', gap: 10, marginBottom: 12 }}>
                <div><div className="lab" style={{ fontSize: 10, color: '#6f6e69', letterSpacing: '.1em' }}>SAMPLE</div><div style={{ fontSize: 17, fontWeight: 600 }}>{stats.count}</div></div>
                <div><div className="lab" style={{ fontSize: 10, color: '#6f6e69', letterSpacing: '.1em' }}>AVG</div><div style={{ fontSize: 17, fontWeight: 600 }}>{stats.avg}<span className="mono" style={{ fontSize: 10, marginLeft: 3 }}>ms</span></div></div>
                <div><div className="lab" style={{ fontSize: 10, color: '#6f6e69', letterSpacing: '.1em' }}>MAX</div><div style={{ fontSize: 17, fontWeight: 600, color: stats.max > 15000 ? 'var(--amber)' : 'inherit' }}>{stats.max}<span className="mono" style={{ fontSize: 10, marginLeft: 3 }}>ms</span></div></div>
              </div>
            ) : null}
            {timings.error ? <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{timings.error}</div> : timingList.length === 0 ? (
              <Empty icon="Gauge" text="还没有耗时记录" />
            ) : (
              <div className="tbl-wrap" style={{ maxHeight: 344, overflow: 'auto' }}>
                <table>
                  <thead><tr><th>时间</th><th style={{ width: 88 }}>耗时</th><th>结果</th></tr></thead>
                  <tbody>
                    {timingList.map(function (t, i) {
                      var slow = Number(t.duration_ms) > 15000;
                      return (
                        <tr key={i}>
                          <td className="mono">{t.at}</td>
                          <td className="mono" style={{ color: slow ? 'var(--amber)' : 'var(--text-2)' }}>{t.duration_ms}</td>
                          <td className="mono" style={{ fontSize: 11 }}>
                            {t.outcome || '-'}{t.error_code ? ' / ' + t.error_code : ''}
                            {t.request_id ? <div style={{ color: '#5f5e5a' }}>{t.request_id}</div> : null}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      </div>
    );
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
      return (
        <div className="stat">
          <div className="lab">{label}</div>
          <div className="val">{value || '-'}</div>
          {sub ? <div className="sub">{sub}</div> : null}
        </div>
      );
    }
    return (
      <div>
        <div className="tbl-toolbar">
          <div className="tbl-title">运行环境</div>
          <button className="btn btn-ghost" onClick={function () { system.reload(); }}><Icon name="RotateCw" size={13} /> 刷新</button>
        </div>
        <div className="grid c4" style={{ marginBottom: 14 }}>
          {card('Relay 版本', d.relay_version, d.os_arch)}
          {card('Go 版本', (d.go_version || '').replace('go', 'Go '), '启动于 ' + (d.started_at || '-'))}
          {card('运行时长', d.uptime_seconds ? formatDuration(d.uptime_seconds) : '-', '进程启动至今')}
          {card('数据库版本', schema.applied ? ('v' + schema.applied) : '-', schema.up_to_date ? '已是最新' : ('期望 v' + (schema.expected || '?')))}
        </div>
        <div className="grid c4" style={{ marginBottom: 14 }}>
          {card('AI 模型', ai.enabled ? (ai.model || '已启用') : '未启用', ai.provider ? ('提供方 ' + ai.provider) : '在系统设置中配置')}
          {card('限流/分钟', String(limits.rate_limit_per_minute || 0), '确认有效期 ' + (limits.confirmation_ttl_seconds || 0) + ' 秒')}
          {card('去重保留', (limits.dedup_retention_hours || 0) + ' 小时', 'WordPress 超时 ' + (limits.wp_http_timeout_ms || 0) + ' ms')}
          {card('SSRF 私网', limits.ssrf_allow_private ? '允许' : '禁止', '每页上限 ' + (limits.wp_per_page_max || 0))}
        </div>
        <div className="tbl-wrap">
          <table>
            <thead><tr><th style={{ width: 60 }}>ID</th><th>站点</th><th>状态</th><th>WordPress</th><th>插件</th></tr></thead>
            <tbody>
              {sites.map(function (site) {
                return (
                  <tr key={site.id}>
                    <td className="mono">{site.id}</td>
                    <td>{site.name}<div className="sub mono">{site.url}</div></td>
                    <td><span className={'pill ' + (site.status === 'active' ? 'ok' : 'warn')}>{site.status}</span></td>
                    <td className="mono">{site.wp_version || '-'}</td>
                    <td className="mono">{site.plugin_version || '-'}</td>
                  </tr>
                );
              })}
              {sites.length === 0 ? (<tr><td colSpan="5"><Empty icon="Globe" text="尚未接入站点" /></td></tr>) : null}
            </tbody>
          </table>
        </div>
      </div>
    );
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
      setForm(function (f) { return Object.assign({}, f, { [key]: value }); });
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
        var payload = await api('/admin/api/settings', { values: values }, 'PUT');
        props.notify('配置已保存并生效：' + ((payload.updated || []).join('、') || '无变更'));
        setApiKey('');
        res.reload();
      } catch (e) { props.notify('保存失败：' + e.message, 'bad'); }
      setSaving(false);
    }

    async function testAI() {
      setTesting(true);
      setTestResult({ tone: 'info', text: '正在测试…' });
      try {
        var payload = await api('/admin/api/ai/test', { prompt: '只回复：pong' });
        setTestResult({ tone: 'ok', text: 'AI 正常：model=' + payload.model + '，耗时 ' + payload.latency_ms + 'ms' });
      } catch (e) {
        setTestResult({ tone: 'bad', text: 'AI 测试失败：' + e.message });
      }
      setTesting(false);
    }

    if (res.loading && !res.data) return <div className="card"><Skeleton rows={8} /></div>;
    if (res.error) return <div className="banner banner-bad"><Icon name="AlertTriangle" size={14} />{res.error}</div>;
    if (!form) return null;

    var overridden = (res.data && res.data.overridden) || [];

    return (
      <div>
        <div className="grid c2">
          <div className="card">
            <div className="card-head"><Icon name="Sparkles" size={14} /><h3>AI 编排</h3></div>
            <label className="switch" style={{ marginBottom: 14 }}>
              <input type="checkbox" checked={form.aiEnabled} onChange={function (e) { set('aiEnabled', e.target.checked); }} />
              <span>启用 AI 编排</span>
            </label>
            <div className="row c2">
              <div className="field">
                <label>Provider</label>
                <select value={form.provider} onChange={function (e) { set('provider', e.target.value); }}>
                  <option value="openai">openai</option>
                  <option value="deepseek">deepseek</option>
                  <option value="openai_compatible">openai_compatible</option>
                </select>
              </div>
              <div className="field">
                <label>模型 ID</label>
                <input type="text" value={form.model} placeholder="官方文档核实的模型 ID"
                  onChange={function (e) { set('model', e.target.value); }} />
              </div>
            </div>
            <div className="field">
              <label>Base URL</label>
              <input type="text" value={form.baseUrl} placeholder="https://api.openai.com/v1"
                onChange={function (e) { set('baseUrl', e.target.value); }} />
              <div className="help">openai_compatible 必填，且必须是 HTTPS。</div>
            </div>
            <div className="field">
              <label>API Key</label>
              <input type="password" autoComplete="new-password" value={apiKey} placeholder="已配置则留空表示不修改"
                onChange={function (e) { setApiKey(e.target.value); }} />
            </div>
            <div className="row c3">
              <div className="field" style={{ marginBottom: 0 }}>
                <label>超时（ms）</label>
                <input type="number" min="1000" max="120000" value={form.timeout} onChange={function (e) { set('timeout', e.target.value); }} />
              </div>
              <div className="field" style={{ marginBottom: 0 }}>
                <label>最大输出 tokens（0 = 不限制）</label>
                <input type="number" min="0" max="1000000" value={form.tokens} onChange={function (e) { set('tokens', e.target.value); }} />
              </div>
              <div className="field" style={{ marginBottom: 0 }}>
                <label>上下文（轮，0 = 不限制）</label>
                <input type="number" min="0" max="10000" value={form.turns} onChange={function (e) { set('turns', e.target.value); }} />
              </div>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10, marginTop: 16, flexWrap: 'wrap' }}>
              <button className="btn" onClick={testAI} disabled={testing}>
                <Icon name="FlaskConical" size={13} /> {testing ? '测试中…' : '测试 AI 连接'}
              </button>
              {testResult ? (
                <span className="mono" style={{ color: testResult.tone === 'bad' ? '#ef7269' : (testResult.tone === 'ok' ? '#57c46a' : 'var(--muted)'), fontSize: 11.5 }}>
                  {testResult.text}
                </span>
              ) : null}
            </div>
          </div>

          <div>
            <div className="card">
              <div className="card-head"><Icon name="Timer" size={14} /><h3>限流、确认与去重</h3></div>
              <div className="row c3">
                <div className="field" style={{ marginBottom: 0 }}>
                  <label>每分钟限流</label>
                  <input type="number" min="1" max="6000" value={form.rate} onChange={function (e) { set('rate', e.target.value); }} />
                </div>
                <div className="field" style={{ marginBottom: 0 }}>
                  <label>确认有效期（s）</label>
                  <input type="number" min="60" max="900" value={form.confirmTtl} onChange={function (e) { set('confirmTtl', e.target.value); }} />
                </div>
                <div className="field" style={{ marginBottom: 0 }}>
                  <label>去重保留（h）</label>
                  <input type="number" min="1" max="8760" value={form.dedup} onChange={function (e) { set('dedup', e.target.value); }} />
                </div>
              </div>
            </div>

            <div className="card">
              <div className="card-head"><Icon name="ServerCog" size={14} /><h3>WordPress 与安全</h3></div>
              <div className="row c3">
                <div className="field">
                  <label>WP 超时（ms）</label>
                  <input type="number" min="1000" max="120000" value={form.wpTimeout} onChange={function (e) { set('wpTimeout', e.target.value); }} />
                </div>
                <div className="field">
                  <label>分页上限</label>
                  <input type="number" min="1" max="100" value={form.wpPerPage} onChange={function (e) { set('wpPerPage', e.target.value); }} />
                </div>
                <div className="field">
                  <label>事件轮询（s）</label>
                  <input type="number" min="10" max="3600" value={form.poll} onChange={function (e) { set('poll', e.target.value); }} />
                </div>
              </div>
              <label className="switch">
                <input type="checkbox" checked={form.ssrf} onChange={function (e) { set('ssrf', e.target.checked); }} />
                <span>允许访问私网 / 环回站点 <span className="mono" style={{ color: 'var(--amber)' }}>高风险</span></span>
              </label>
              <div className="help" style={{ fontSize: 10.5, color: '#6b6a66', marginTop: 6, marginLeft: 39 }}>
                关闭时 Relay 会拒绝解析到内网地址的站点 URL，仅在确有评审依据时开启。
              </div>
            </div>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginTop: 16, flexWrap: 'wrap' }}>
          <button className="btn btn-primary" onClick={save} disabled={saving}>
            <Icon name="Save" size={13} /> {saving ? '保存中…' : '保存配置'}
          </button>
          <button className="btn" onClick={res.reload}><Icon name="RotateCcw" size={13} /> 重新读取</button>
          <span className="mono" style={{ fontSize: 11 }}>
            {overridden.length ? '已覆盖环境变量的键：' + overridden.join('、') : '当前使用环境变量默认值'}
          </span>
        </div>
      </div>
    );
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
      setToast({ message: message, tone: tone || 'ok' });
      if (toastTimer.current) clearTimeout(toastTimer.current);
      toastTimer.current = setTimeout(function () { setToast(null); }, 4200);
    }

    async function loadSession() {
      try {
        var s = await api('/admin/api/session');
        if (s.authenticated) CSRF = s.csrf || CSRF;
        setSession(s);
        setBootError('');
      } catch (e) {
        setBootError(e.message);
        setSession({ authenticated: false, has_credential: true });
      }
    }

    useEffect(function () { loadSession(); }, []);

    async function retryTask(id) {
      try {
        await api('/admin/api/tasks/' + id + '/retry', {});
        notify('任务 #' + id + ' 已重新入队');
        setRefreshKey(function (k) { return k + 1; });
      } catch (e) { notify('重试失败：' + e.message, 'bad'); }
    }

    async function cancelTask(id) {
      try {
        await api('/admin/api/tasks/' + id + '/cancel', {});
        notify('任务 #' + id + ' 已取消');
        setRefreshKey(function (k) { return k + 1; });
      } catch (e) { notify('取消失败：' + e.message, 'bad'); }
    }

    async function reconcileTask(id) {
      try {
        var result = await api('/admin/api/tasks/' + id + '/reconcile', {});
        var label = { succeeded: '已确认完成', not_occurred: '确认未执行（可重试）', unknown: '仍无法判断' }[result.outcome] || result.outcome;
        notify('任务 #' + id + ' 核对结果：' + label + (result.detail ? '（' + result.detail + '）' : ''));
        setRefreshKey(function (k) { return k + 1; });
      } catch (e) { notify('核对失败：' + e.message, 'bad'); }
    }

    async function logout() {
      try { await api('/admin/api/logout', {}); } catch (e) { /* 忽略 */ }
      CSRF = '';
      setSession({ authenticated: false, has_credential: true });
      setPage('overview');
    }

    if (!session) {
      return <div className="boot">正在校验会话…</div>;
    }

    if (!session.authenticated) {
      return (
        <div>
          <LoginView hasCredential={session.has_credential} notice={bootError} onLogin={function (payload) {
            CSRF = payload.csrf || '';
            setBootError('');
            notify('登录成功：' + payload.user.name);
            loadSession();
          }} />
          {toast ? <Toast toast={toast} /> : null}
        </div>
      );
    }

    var meta = PAGE_META[page] || PAGE_META.overview;
    var props = { session: session, notify: notify, navigate: setPage, retryTask: retryTask, reconcileTask: reconcileTask, cancelTask: cancelTask };

    var body = null;
    if (page === 'overview') body = <OverviewPage {...props} />;
    else if (page === 'ilink') body = <IlinkPage {...props} />;
    else if (page === 'sites') body = <SitesPage {...props} />;
    else if (page === 'pairing') body = <PairingPage {...props} />;
    else if (page === 'binding') body = <BindingPage {...props} />;
    else if (page === 'tasks') body = <TasksPage {...props} />;
    else if (page === 'users') body = <UsersPage {...props} />;
    else if (page === 'principals') body = <PrincipalsPage {...props} />;
    else if (page === 'audit') body = <AuditPage {...props} />;
    else if (page === 'diagnostics') body = <DiagnosticsPage {...props} />;
    else if (page === 'system') body = <SystemPage {...props} />;
    else if (page === 'settings') body = <SettingsPage {...props} />;

    var initial = (session.user && session.user.name ? session.user.name : 'A').slice(0, 1).toUpperCase();

    return (
      <div className="shell">
        {navOpen ? <div className="side-scrim" onClick={function () { setNavOpen(false); }} /> : null}
        <aside className={'side' + (navOpen ? ' open' : '')}>
          <div className="side-head">
            <span className="mark">W</span>
            <span>
              <b>WP Bot Assistant</b>
              <span>Relay Console</span>
            </span>
          </div>
          <nav className="side-nav">
            {NAV.map(function (group) {
              return (
                <div className="nav-group" key={group.group}>
                  <div className="nav-group-label">{group.group}</div>
                  {group.items.map(function (item) {
                    return (
                      <button key={item.id} className={'nav-item' + (page === item.id ? ' active' : '')}
                        onClick={function () { setPage(item.id); setNavOpen(false); }}>
                        <Icon name={item.icon} size={14} />
                        <span>{item.label}</span>
                      </button>
                    );
                  })}
                </div>
              );
            })}
          </nav>
          <div className="side-foot">
            <span className="avatar">{initial}</span>
            <span className="who">
              <strong>{session.user ? session.user.name : '-'}</strong>
              <small>uid {session.user ? session.user.id : '-'}</small>
            </span>
            <button className="icon-btn" title="退出登录" onClick={logout}><Icon name="LogOut" size={14} /></button>
          </div>
        </aside>

        <div className="main">
          <header className="topbar">
            <button className="icon-btn menu-btn" title="菜单" onClick={function () { setNavOpen(true); }}>
              <Icon name="Menu" size={16} />
            </button>
            <h1>{meta.title}</h1>
            <span className="crumb">{meta.crumb}</span>
            <span className="grow" />
            <span className="chip expire"><span className="dot" />{session.expires_at ? '会话至 ' + session.expires_at : '会话有效'}</span>
            <button className="icon-btn" title="刷新当前页" onClick={function () { setRefreshKey(function (k) { return k + 1; }); }}>
              <Icon name="RefreshCw" size={14} />
            </button>
          </header>

          <div className="content">
            <div className="page-head">
              <div className="txt">
                <h2>{meta.title}</h2>
                <p>{meta.desc}</p>
              </div>
            </div>
            <div key={page + ':' + refreshKey}>{body}</div>
          </div>
        </div>

        {toast ? <Toast toast={toast} /> : null}
      </div>
    );
  }

  function Toast(props) {
    var bad = props.toast.tone === 'bad';
    return (
      <div className={'toast' + (bad ? ' bad' : '')}>
        <Icon name={bad ? 'AlertCircle' : 'CheckCircle2'} size={15} />
        <span>{props.toast.message}</span>
      </div>
    );
  }

  /* ================= 错误兜底（生产级：出错不白屏） ================= */
  class ErrorBoundary extends React.Component {
    constructor(props) {
      super(props);
      this.state = { error: null };
    }
    static getDerivedStateFromError(error) {
      return { error: error };
    }
    render() {
      if (this.state.error) {
        return (
          <div style={{ padding: 24, fontFamily: 'monospace', fontSize: 12, color: '#e5534b', background: '#121212', minHeight: '100vh' }}>
            <h2 style={{ color: '#e9e8e5' }}>管理台渲染出错</h2>
            <p>{String(this.state.error && this.state.error.message || this.state.error)}</p>
            <pre style={{ whiteSpace: 'pre-wrap', color: '#b6b5b0' }}>{String(this.state.error && this.state.error.stack || '')}</pre>
            <button onClick={function () { location.reload(); }}>刷新页面</button>
          </div>
        );
      }
      return this.props.children;
    }
  }

  window.addEventListener('error', function (event) {
    var root = document.getElementById('root');
    if (!root || root.childElementCount > 0) return;
    root.innerHTML = '<div style="padding:24px;font-family:monospace;font-size:12px;color:#e5534b">' +
      '<h2 style="color:#e9e8e5">管理台脚本错误</h2><pre style="white-space:pre-wrap">' +
      String((event.error && event.error.stack) || event.message || 'unknown error').replace(/</g, '&lt;') +
      '</pre></div>';
  });

  ReactDOM.createRoot(document.getElementById('root')).render(<ErrorBoundary><App /></ErrorBoundary>);
})();

import React, { useState, useEffect, useRef } from 'react';

const API_BASE = import.meta.env.VITE_API_URL || '';

function getDeviceVoterId() {
  let id = localStorage.getItem('pulse_voter_id');
  if (!id) {
    id = 'voter_' + Math.random().toString(36).substring(2, 12) + Date.now().toString(36);
    localStorage.setItem('pulse_voter_id', id);
  }
  return id;
}

export default function App() {
  const [theme, setTheme] = useState('dark');
  const [mode, setMode] = useState('voter'); // 'voter' | 'admin'
  const [polls, setPolls] = useState([]);
  const [selectedPoll, setSelectedPoll] = useState(null);
  const [votedPolls, setVotedPolls] = useState(() => {
    try {
      return JSON.parse(localStorage.getItem('pulse_voted_polls') || '{}');
    } catch {
      return {};
    }
  });

  // Admin state (Username & Password ONLY for Admin)
  const [adminToken, setAdminToken] = useState(() => localStorage.getItem('pulse_admin_token') || '');
  const [adminUser, setAdminUser] = useState(() => localStorage.getItem('pulse_admin_user') || '');
  const [loginUsername, setLoginUsername] = useState('admin');
  const [loginPassword, setLoginPassword] = useState('');
  const [authError, setAuthError] = useState('');

  // Create Poll Form (Admin only)
  const [newTitle, setNewTitle] = useState('');
  const [newDesc, setNewDesc] = useState('');
  const [newOptions, setNewOptions] = useState(['', '']);
  const [statusBanner, setStatusBanner] = useState('');

  // Built-in Port Forwarder / Tunnel state
  const [tunnelInfo, setTunnelInfo] = useState({
    status: 'starting',
    public_url: window.location.origin,
    provider: 'detecting',
    message: 'Checking built-in port forwarder...'
  });

  const wsRef = useRef(null);

  // Check URL for shared poll route: /poll/<id> or ?poll=<id>
  useEffect(() => {
    const pathMatch = window.location.pathname.match(/^\/poll\/([a-zA-Z0-9_-]+)/);
    const queryPoll = new URLSearchParams(window.location.search).get('poll');
    const sharedId = pathMatch ? pathMatch[1] : queryPoll;
    if (sharedId) {
      setMode('voter');
      fetchSinglePoll(sharedId);
    }
  }, []);

  // Poll tunnel status & poll list
  useEffect(() => {
    fetchTunnel();
    fetchPolls();
    const interval = setInterval(() => {
      fetchTunnel();
      fetchPolls();
    }, 5000);
    return () => clearInterval(interval);
  }, []);

  // Real-time WebSocket subscription for active poll
  useEffect(() => {
    if (!selectedPoll?.id) return;
    if (wsRef.current) {
      wsRef.current.close();
    }

    const base = API_BASE || window.location.origin;
    const wsUrl = base.replace(/^http/, 'ws') + `/ws/${selectedPoll.id}`;
    const socket = new WebSocket(wsUrl);
    wsRef.current = socket;

    socket.onmessage = (event) => {
      try {
        const updated = JSON.parse(event.data);
        setSelectedPoll(updated);
        setPolls((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
      } catch (e) {
        console.error('WS parse error', e);
      }
    };

    return () => socket.close();
  }, [selectedPoll?.id]);

  async function fetchTunnel() {
    try {
      const res = await fetch(`${API_BASE}/api/tunnel`);
      if (res.ok) {
        const data = await res.json();
        setTunnelInfo(data);
      }
    } catch {}
  }

  async function fetchPolls() {
    try {
      const res = await fetch(`${API_BASE}/api/polls`);
      if (res.ok) {
        const data = await res.json();
        setPolls(data);
        if (!selectedPoll && data.length > 0) {
          setSelectedPoll(data[0]);
        }
      }
    } catch {}
  }

  async function fetchSinglePoll(id) {
    try {
      const res = await fetch(`${API_BASE}/api/polls/${id}`);
      if (res.ok) {
        const data = await res.json();
        setSelectedPoll(data);
      }
    } catch {}
  }

  // Admin Login Handler
  async function handleAdminLogin(e) {
    e.preventDefault();
    setAuthError('');
    try {
      const res = await fetch(`${API_BASE}/api/admin/login`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: loginUsername, password: loginPassword })
      });
      const data = await res.json();
      if (!res.ok) {
        setAuthError(data.error || 'Login failed');
        return;
      }
      setAdminToken(data.token);
      setAdminUser(data.username);
      localStorage.setItem('pulse_admin_token', data.token);
      localStorage.setItem('pulse_admin_user', data.username);
      setLoginPassword('');
      flashMessage('ADMIN SESSION AUTHENTICATED');
    } catch {
      setAuthError('Cannot reach backend server');
    }
  }

  function handleAdminLogout() {
    setAdminToken('');
    setAdminUser('');
    localStorage.removeItem('pulse_admin_token');
    localStorage.removeItem('pulse_admin_user');
    setMode('voter');
  }

  // Admin Create Poll
  async function handleCreatePoll(e) {
    e.preventDefault();
    const cleaned = newOptions.map((o) => o.trim()).filter(Boolean);
    if (!newTitle.trim() || cleaned.length < 2) {
      flashMessage('ENTER A QUESTION AND AT LEAST 2 OPTIONS');
      return;
    }
    try {
      const res = await fetch(`${API_BASE}/api/admin/polls`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${adminToken}`
        },
        body: JSON.stringify({
          title: newTitle,
          description: newDesc,
          options: cleaned
        })
      });
      const data = await res.json();
      if (res.ok) {
        setPolls((prev) => [data, ...prev]);
        setSelectedPoll(data);
        setNewTitle('');
        setNewDesc('');
        setNewOptions(['', '']);
        flashMessage('POLL BROADCAST LAUNCHED // READY TO SHARE');
      } else {
        flashMessage(data.error || 'FAILED TO CREATE POLL');
      }
    } catch {
      flashMessage('NETWORK ERROR CREATING POLL');
    }
  }

  async function handleTogglePoll(pollId) {
    const res = await fetch(`${API_BASE}/api/admin/polls/${pollId}/toggle`, {
      method: 'PATCH',
      headers: { Authorization: `Bearer ${adminToken}` }
    });
    if (res.ok) {
      const updated = await res.json();
      setPolls((prev) => prev.map((p) => (p.id === updated.id ? updated : p)));
      if (selectedPoll?.id === updated.id) setSelectedPoll(updated);
    }
  }

  async function handleDeletePoll(pollId) {
    const res = await fetch(`${API_BASE}/api/admin/polls/${pollId}`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${adminToken}` }
    });
    if (res.ok) {
      const remaining = polls.filter((p) => p.id !== pollId);
      setPolls(remaining);
      if (selectedPoll?.id === pollId) {
        setSelectedPoll(remaining[0] || null);
      }
      flashMessage('POLL DELETED');
    }
  }

  async function handleRestartTunnel() {
    flashMessage('RESTARTING BUILT-IN PORT FORWARDER...');
    await fetch(`${API_BASE}/api/tunnel/restart`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${adminToken}` }
    });
    setTimeout(fetchTunnel, 2500);
  }

  // Passwordless User Vote Submission
  async function handleVote(optionId) {
    if (!selectedPoll) return;
    if (votedPolls[selectedPoll.id]) {
      flashMessage('YOU HAVE ALREADY VOTED ON THIS POLL');
      return;
    }
    try {
      const res = await fetch(`${API_BASE}/api/polls/${selectedPoll.id}/vote`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          option_id: optionId,
          voter_id: getDeviceVoterId()
        })
      });
      const data = await res.json();
      if (res.ok) {
        setSelectedPoll(data);
        const nextVoted = { ...votedPolls, [selectedPoll.id]: optionId };
        setVotedPolls(nextVoted);
        localStorage.setItem('pulse_voted_polls', JSON.stringify(nextVoted));
        flashMessage('VOTE RECORDED IN REAL TIME');
      } else {
        flashMessage(data.error || 'VOTE REJECTED');
      }
    } catch {
      flashMessage('FAILED TO SUBMIT VOTE');
    }
  }

  function getShareableLink(pollId) {
    const base =
      tunnelInfo.status === 'connected' && tunnelInfo.public_url
        ? tunnelInfo.public_url
        : window.location.origin;
    return `${base}/poll/${pollId}`;
  }

  function copyLink(url) {
    navigator.clipboard.writeText(url);
    flashMessage(`COPIED SHAREABLE URL: ${url}`);
  }

  function flashMessage(msg) {
    setStatusBanner(msg);
    setTimeout(() => setStatusBanner(''), 4000);
  }

  return (
    <div className={`app-shell ${theme}`}>
      {/* Top Telemetry Bar */}
      <header className="top-bar glass-panel">
        <div className="brand-block">
          <span className="pulse-dot" />
          <div>
            <h1 className="dot-title">PULSE // POLL</h1>
            <p className="sub-mono">REAL-TIME ENGINE • BUILT-IN PORT FORWARDER</p>
          </div>
        </div>

        <div className="nav-actions">
          <div className={`tunnel-pill ${tunnelInfo.status}`}>
            <span className="status-indicator" />
            <span>
              {tunnelInfo.status === 'connected'
                ? `PUBLIC TUNNEL LIVE (${tunnelInfo.provider.toUpperCase()})`
                : 'LOCAL NETWORK MODE'}
            </span>
          </div>

          <div className="role-switcher">
            <button
              className={`role-btn ${mode === 'voter' ? 'active' : ''}`}
              onClick={() => setMode('voter')}
            >
              USER // VOTE (NO LOGIN)
            </button>
            <button
              className={`role-btn ${mode === 'admin' ? 'active' : ''}`}
              onClick={() => setMode('admin')}
            >
              ADMIN // CONSOLE
            </button>
          </div>

          <button
            className="icon-btn"
            onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
            title="Toggle Nothing OS Theme"
          >
            {theme === 'dark' ? '☀' : '☾'}
          </button>
        </div>
      </header>

      {statusBanner && <div className="toast-banner">{statusBanner}</div>}

      {/* MODE 1: PASSWORDLESS USER (VOTER) PORTAL */}
      {mode === 'voter' && (
        <main className="workspace-grid">
          <aside className="glass-panel sidebar-panel">
            <div className="panel-header">
              <span className="step-tag">01 // ACTIVE POLLS</span>
              <span className="badge">{polls.length}</span>
            </div>
            <p className="hint-text">No login required. Select any live poll below to cast your vote.</p>
            <div className="poll-list">
              {polls.length === 0 && <div className="empty-box">No polls broadcast yet. Switch to Admin Console to create one.</div>}
              {polls.map((p) => (
                <button
                  key={p.id}
                  className={`poll-card-item ${selectedPoll?.id === p.id ? 'selected' : ''}`}
                  onClick={() => {
                    setSelectedPoll(p);
                    window.history.replaceState(null, '', `/poll/${p.id}`);
                  }}
                >
                  <div className="poll-item-top">
                    <span className={`live-tag ${p.active ? 'open' : 'closed'}`}>
                      {p.active ? '● LIVE' : '■ CLOSED'}
                    </span>
                    <span className="votes-mini">{p.total_votes} VOTES</span>
                  </div>
                  <div className="poll-item-title">{p.title}</div>
                </button>
              ))}
            </div>
          </aside>

          <section className="glass-panel stage-panel">
            {!selectedPoll ? (
              <div className="empty-stage">
                <h2 className="dot-title">AWAITING BROADCAST</h2>
                <p>Ask the Admin to launch a poll or share a direct poll link.</p>
              </div>
            ) : (
              <>
                <div className="stage-header">
                  <div>
                    <span className="step-tag">
                      POLL ID: #{selectedPoll.id.toUpperCase()} • {selectedPoll.active ? 'ACCEPTING VOTES' : 'VOTING CLOSED'}
                    </span>
                    <h2 className="poll-main-title">{selectedPoll.title}</h2>
                    {selectedPoll.description && <p className="poll-desc">{selectedPoll.description}</p>}
                  </div>
                  <button
                    className="action-btn secondary"
                    onClick={() => copyLink(getShareableLink(selectedPoll.id))}
                  >
                    COPY SHARE LINK
                  </button>
                </div>

                <div className="options-stack">
                  {selectedPoll.options.map((opt) => {
                    const pct =
                      selectedPoll.total_votes > 0
                        ? Math.round((opt.votes / selectedPoll.total_votes) * 100)
                        : 0;
                    const isMyChoice = votedPolls[selectedPoll.id] === opt.id;
                    const alreadyVoted = Boolean(votedPolls[selectedPoll.id]);

                    return (
                      <button
                        key={opt.id}
                        disabled={!selectedPoll.active || alreadyVoted}
                        onClick={() => handleVote(opt.id)}
                        className={`vote-option-card ${isMyChoice ? 'chosen' : ''}`}
                      >
                        <div className="progress-fill" style={{ width: `${pct}%` }} />
                        <div className="option-content">
                          <span className="option-label">
                            {opt.text} {isMyChoice && <em className="your-vote-pill">YOUR VOTE</em>}
                          </span>
                          <span className="option-stats">
                            <strong>{pct}%</strong> ({opt.votes})
                          </span>
                        </div>
                      </button>
                    );
                  })}
                </div>

                <div className="stage-footer">
                  <span>TOTAL PARTICIPANTS: <strong>{selectedPoll.total_votes}</strong></span>
                  <span>
                    {votedPolls[selectedPoll.id]
                      ? '✓ BALLOT LOCKED FOR THIS DEVICE'
                      : 'CLICK ANY OPTION TO VOTE INSTANTLY (NO ACCOUNT NEEDED)'}
                  </span>
                </div>
              </>
            )}
          </section>
        </main>
      )}

      {/* MODE 2: ADMIN CONSOLE (USERNAME + PASSWORD PROTECTED) */}
      {mode === 'admin' && !adminToken && (
        <main className="auth-container">
          <form className="glass-panel auth-card" onSubmit={handleAdminLogin}>
            <span className="step-tag">RESTRICTED // ADMIN ACCESS ONLY</span>
            <h2 className="dot-title">ADMIN SIGN IN</h2>
            <p className="hint-text">
              Only Admins require credentials to create polls & manage public links. Voters participate without logging in.
            </p>

            {authError && <div className="error-box">{authError}</div>}

            <label className="field-label">ADMIN USERNAME</label>
            <input
              type="text"
              className="dot-input"
              value={loginUsername}
              onChange={(e) => setLoginUsername(e.target.value)}
              placeholder="admin"
              required
            />

            <label className="field-label">ADMIN PASSWORD</label>
            <input
              type="password"
              className="dot-input"
              value={loginPassword}
              onChange={(e) => setLoginPassword(e.target.value)}
              placeholder="Enter admin password"
              required
            />

            <button type="submit" className="action-btn primary full-width">
              UNLOCK ADMIN CONSOLE
            </button>
          </form>
        </main>
      )}

      {mode === 'admin' && adminToken && (
        <main className="admin-grid">
          {/* Built-In Port Forwarding Control Card */}
          <section className="glass-panel tunnel-card">
            <div className="panel-header">
              <span className="step-tag">01 // IN-BUILT PORT FORWARDING & SHARING</span>
              <button className="mini-btn" onClick={handleRestartTunnel}>
                ↻ REFRESH TUNNEL
              </button>
            </div>
            <div className="tunnel-row">
              <div className="tunnel-url-box">
                <code>{tunnelInfo.public_url || window.location.origin}</code>
              </div>
              <button
                className="action-btn primary"
                onClick={() => copyLink(tunnelInfo.public_url || window.location.origin)}
              >
                COPY PUBLIC PORTAL URL
              </button>
            </div>
            <p className="hint-text">
              Status: <strong>{tunnelInfo.status.toUpperCase()}</strong> ({tunnelInfo.message}). Share any poll link below—voters open it directly with zero login.
            </p>
          </section>

          {/* Create Poll Form (Admin Only) */}
          <section className="glass-panel create-card">
            <div className="panel-header">
              <span className="step-tag">02 // CREATE NEW POLL ({adminUser.toUpperCase()})</span>
              <button className="mini-btn danger" onClick={handleAdminLogout}>
                LOGOUT
              </button>
            </div>

            <form onSubmit={handleCreatePoll}>
              <label className="field-label">POLL QUESTION</label>
              <input
                type="text"
                className="dot-input"
                placeholder="e.g., Which backend stack scales best in 2026?"
                value={newTitle}
                onChange={(e) => setNewTitle(e.target.value)}
                required
              />

              <label className="field-label">CONTEXT / DESCRIPTION (OPTIONAL)</label>
              <input
                type="text"
                className="dot-input"
                placeholder="Live audience benchmark"
                value={newDesc}
                onChange={(e) => setNewDesc(e.target.value)}
              />

              <label className="field-label">VOTING OPTIONS</label>
              {newOptions.map((opt, idx) => (
                <div key={idx} className="option-input-row">
                  <input
                    type="text"
                    className="dot-input"
                    placeholder={`Option ${idx + 1}`}
                    value={opt}
                    onChange={(e) => {
                      const copy = [...newOptions];
                      copy[idx] = e.target.value;
                      setNewOptions(copy);
                    }}
                    required
                  />
                  {newOptions.length > 2 && (
                    <button
                      type="button"
                      className="mini-btn danger"
                      onClick={() => setNewOptions(newOptions.filter((_, i) => i !== idx))}
                    >
                      ✕
                    </button>
                  )}
                </div>
              ))}

              <div className="form-actions">
                {newOptions.length < 6 && (
                  <button
                    type="button"
                    className="action-btn secondary"
                    onClick={() => setNewOptions([...newOptions, ''])}
                  >
                    + ADD OPTION
                  </button>
                )}
                <button type="submit" className="action-btn primary">
                  LAUNCH & GENERATE SHARE LINK
                </button>
              </div>
            </form>
          </section>

          {/* Admin Live Telemetry & Share Links */}
          <section className="glass-panel manage-card">
            <div className="panel-header">
              <span className="step-tag">03 // MANAGE & SHARE POLLS</span>
              <span className="badge">{polls.length} TOTAL</span>
            </div>

            <div className="admin-poll-list">
              {polls.map((p) => {
                const shareUrl = getShareableLink(p.id);
                return (
                  <div key={p.id} className="admin-poll-box">
                    <div className="admin-poll-top">
                      <div>
                        <span className={`live-tag ${p.active ? 'open' : 'closed'}`}>
                          {p.active ? '● LIVE' : '■ CLOSED'}
                        </span>
                        <h3>{p.title}</h3>
                      </div>
                      <span className="votes-mini">{p.total_votes} VOTES</span>
                    </div>

                    <div className="share-strip">
                      <input type="text" readOnly value={shareUrl} className="share-url-input" />
                      <button className="mini-btn accent" onClick={() => copyLink(shareUrl)}>
                        COPY LINK
                      </button>
                      <button
                        className="mini-btn"
                        onClick={() => {
                          setSelectedPoll(p);
                          setMode('voter');
                        }}
                      >
                        OPEN
                      </button>
                      <button className="mini-btn" onClick={() => handleTogglePoll(p.id)}>
                        {p.active ? 'CLOSE' : 'REOPEN'}
                      </button>
                      <button className="mini-btn danger" onClick={() => handleDeletePoll(p.id)}>
                        DELETE
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </section>
        </main>
      )}
    </div>
  );
}

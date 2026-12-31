// Node preloads must use CommonJS.
const { Server } = require('node:http');
const { isIP } = require('node:net');

// Reject lists/arrays rather than guessing which forwarding hop is authoritative.
function singleIP(value) {
  if (typeof value !== 'string') return undefined;
  const ip = value.replace(/^[ \t]+|[ \t]+$/g, '');
  if (ip.includes('%') || !isIP(ip)) return undefined;
  if (isIP(ip) === 4) return ip;
  const normalized = new URL(`http://[${ip}]/`).hostname.slice(1, -1);
  const mapped = /^::ffff:([a-f0-9]{1,4}):([a-f0-9]{1,4})$/.exec(normalized);
  if (!mapped) return normalized;
  const bytes = mapped.slice(1).map(part => Number.parseInt(part, 16));
  return [bytes[0] >> 8, bytes[0] & 255, bytes[1] >> 8, bytes[1] & 255].join('.');
}

function stampAuthIdentity(request, env = process.env) {
  const path = request.url?.split('?')[0] ?? '';
  const auth = path.startsWith('/auth/local/');
  // The local drive is private-network only, so its pages and routes need the same verified peer.
  // Learn plays lesson videos and covers from that drive through /learn/media/.
  const drive = path === '/drive' || path.startsWith('/drive/') || path.startsWith('/learn/media/');
  const publicApi = path.startsWith('/api/') || path.startsWith('/auth/desktop/') || path.startsWith('/auth/mobile/') || path === '/auth/confirm' || path === '/login/sso/start' || path === '/auth/sso/confirm';
  if (!auth && !drive && !publicApi) return;
  const peer = singleIP(request.socket.remoteAddress) ?? '';
  const loopback = peer === '::1' || /^127\./.test(peer);
  const trusted = env.OBSERP_AUTH_TRUST_PROXY === 'loopback' && loopback;
  let ip = peer;
  const forwardingNames = Object.keys(request.headers).filter(name => name === 'forwarded' || name.startsWith('x-forwarded-') || ['x-real-ip', 'x-client-ip', 'cf-connecting-ip', 'true-client-ip'].includes(name));
  // Opt-in front door contract: a loopback proxy overwrites XFF with ONE IP.
  // Tailscale Serve does this; generic append-only forwarding is not supported.
  // A loopback caller with no forwarding header at all did not come through Serve: it is a browser
  // on this computer (http://localhost:<port>, the desktop window) and is identified as itself.
  if (trusted && forwardingNames.length) ip = singleIP(request.headers['x-forwarded-for']);
  // An unverified local proxy hides the real client; do not mistake every remote caller for the same peer.
  if ((drive || publicApi) && loopback && !trusted && forwardingNames.length) ip = undefined;
  // Auth drops forwarding headers. Other routes retain the host and scheme Next needs.
  for (const name of [...(auth ? forwardingNames : []), 'x-bbn-client-ip', 'x-bbn-proxy-token']) delete request.headers[name];
  if (typeof ip === 'string' && isIP(ip) && env.OBSERP_AUTH_PROXY_TOKEN) {
    request.headers['x-bbn-client-ip'] = ip;
    request.headers['x-bbn-proxy-token'] = env.OBSERP_AUTH_PROXY_TOKEN;
  }
}

// Preload runs before standalone Next registers its HTTP request listener.
if (process.env.OBSERP_NATIVE === '1') {
  const emit = Server.prototype.emit;
  Server.prototype.emit = function (event, ...args) {
    if (event === 'request') stampAuthIdentity(args[0]);
    return emit.call(this, event, ...args);
  };
}
module.exports = { stampAuthIdentity };

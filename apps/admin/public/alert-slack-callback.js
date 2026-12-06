// Only send the authorization code to the opener that knows this flow's nonce.
const params = new URLSearchParams(location.search)
history.replaceState(null, '', location.pathname)
const state = params.get('state')
if (window.opener && state) {
    window.addEventListener('message', event => {
        if (event.source !== window.opener || event.data?.type !== 'everstack.slack.challenge' ||
            event.data.state !== state || event.origin === 'null') return
        window.opener.postMessage({
            type: 'everstack.slack.result', state, code: params.get('code'), denied: !!params.get('error'),
        }, event.origin)
        window.close()
    })
    // The readiness signal contains no state, code or identity.
    window.opener.postMessage({ type: 'everstack.slack.ready' }, '*')
} else {
    document.getElementById('status').textContent = 'Return to the destination sheet and connect Slack again.'
}

window.isMagpieManagedProvider = provider => provider.id !== 'agy';

window.nativeAgentProviderRow = ({location, state, loading, usage}, manage) => {
  if (loading && !state) {
    const row = document.createElement('div');
    row.className = 'provider-row provider-skeleton-row native-agent-provider-loading';
    row.setAttribute('aria-busy', 'true');
    const icon = document.createElement('span');
    icon.className = 'setting-skeleton provider-skeleton-icon';
    const identity = document.createElement('span');
    identity.className = 'setting-skeleton provider-skeleton-name';
    identity.style.width = '112px';
    identity.setAttribute('aria-hidden', 'true');
    row.append(icon, identity);
    return row;
  }
  if (state?.status !== 'signed_in' || !state.accounts?.length) return null;

  const account = state.accounts[0];
  const row = document.createElement('button');
  row.type = 'button';
  row.className = 'agent-head provider-head native-agent-provider';

  const icon = document.createElement('img');
  icon.className = 'agent-icon';
  icon.src = 'icons/antigravity-color.svg';
  icon.alt = '';
  icon.setAttribute('aria-hidden', 'true');

  const identity = document.createElement('span');
  identity.className = 'provider-identity';
  const title = document.createElement('span');
  title.className = 'provider-title';
  const name = document.createElement('span');
  name.className = 'agent-name';
  name.textContent = translate('[[i18n:ui.providers_antigravity_cli]]');
  title.append(name);
  const left = (usage?.windows || []).map(item => item.left).filter(Number.isFinite);
  if (left.length && !usage.error) {
    const badge = document.createElement('span');
    badge.className = 'provider-billing';
    badge.textContent = translate('[[i18n:ui.provider_remaining]]').replace('{percent}', Math.round(Math.min(...left)));
    title.append(badge);
  }
  identity.append(title);
  const subtitle = document.createElement('span');
  subtitle.className = 'provider-subtitle';
  const accountName = account.email || account.provider || translate('[[i18n:ui.account]]');
  const source = translate(location === 'cloud' ? '[[i18n:ui.cloud_computer]]' : '[[i18n:ui.this_mac]]');
  subtitle.textContent = [
    translate('[[i18n:ui.provider_signed_in_as]]').replace('{account}', accountName),
    source,
    account.subscription
  ].filter(Boolean).join(' · ');
  subtitle.title = subtitle.textContent;
  identity.append(subtitle);

  const arrow = document.createElement('span');
  arrow.className = 'chevron';
  arrow.setAttribute('aria-hidden', 'true');
  arrow.innerHTML = '<svg viewBox="0 0 16 16"><path d="m6 4 4 4-4 4"/></svg>';
  row.append(icon, identity, arrow);
  row.onclick = manage;
  const wrapper = document.createElement('div');
  wrapper.className = 'provider-row';
  wrapper.append(row);
  return wrapper;
};

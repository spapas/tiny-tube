(() => {
  const t = window.tinyTubeTranslate;
  const root = document.documentElement;
  const languageMenu = document.querySelector('[data-language-menu]');
  if (languageMenu) {
    document.addEventListener('click', event => {
      if (!languageMenu.contains(event.target)) languageMenu.open = false;
    });
    languageMenu.addEventListener('keydown', event => {
      if (event.key === 'Escape' && languageMenu.open) {
        languageMenu.open = false;
        languageMenu.querySelector('summary').focus();
      }
    });
  }
  const shareMenu = document.querySelector('.share-menu');
  if (shareMenu && typeof document.addEventListener === 'function') {
    document.addEventListener('click', event => {
      if (!shareMenu.contains(event.target)) shareMenu.open = false;
    });
    shareMenu.addEventListener('keydown', event => {
      if (event.key === 'Escape' && shareMenu.open) {
        shareMenu.open = false;
        shareMenu.querySelector('summary').focus();
      }
    });
  }
  const searchInput = document.querySelector('.search-form input[type="search"]');
  if (searchInput && typeof document.addEventListener === 'function') {
    document.addEventListener('keydown', event => {
      if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey) return;
      const active = document.activeElement;
      if (active && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA' || active.isContentEditable)) return;
      event.preventDefault();
      searchInput.focus();
    });
  }
  document.querySelectorAll('.video-poster').forEach(image => {
    image.addEventListener('error', () => { image.hidden = true; });
    if (image.complete && !image.naturalWidth) image.hidden = true;
  });
  document.querySelectorAll('[data-delete-video]').forEach(form => form.addEventListener('submit', event => {
    const messages = {
      '/api/admin/users/delete': t('confirm.deleteUser'),
      '/api/admin/lists/delete': t('confirm.deleteList'),
      '/api/admin/orphans/delete': t('confirm.deleteOrphan'),
      '/api/subtitles/delete': t('confirm.deleteSubtitle')
    };
    const path = new URL(form.action, window.location.href).pathname;
    if (!window.confirm(messages[path] || t('confirm.deleteVideo'))) event.preventDefault();
  }));
  document.querySelector('[data-metadata-form]')?.addEventListener('submit', event => {
    const form = event.currentTarget;
    const error = document.getElementById('edit-error');
    for (const [name, maximum] of [['title',512],['desc',8192],['category',256]]) {
      if (new TextEncoder().encode(form.elements[name].value.trim()).length > maximum) {
        event.preventDefault(); error.hidden = false;
        error.textContent = t('edit.fieldTooLong', { Field: t(({title:'field.title',desc:'field.description',category:'field.category'})[name]) });
        form.elements[name].focus(); return;
      }
    }
  });
  const toggle = document.querySelector('[data-theme-toggle]');
  const syncTheme = () => {
    const dark = root.dataset.theme === 'dark';
    toggle?.setAttribute('aria-pressed', String(dark));
    toggle?.setAttribute('aria-label', dark ? t('theme.enableLight') : t('theme.enableDark'));
    if (toggle) toggle.title = toggle.getAttribute('aria-label');
    const label = document.querySelector('[data-theme-label]');
    if (label) label.textContent = dark ? t('theme.dark') : t('theme.light');
  };
  syncTheme();
  toggle?.addEventListener('click', () => {
    root.dataset.theme = root.dataset.theme === 'dark' ? 'light' : 'dark';
    try { localStorage.setItem('tiny-tube-theme', root.dataset.theme); } catch (_) {}
    syncTheme();
  });
  window.addEventListener('storage', event => {
    if (event.key !== 'tiny-tube-theme') return;
    root.dataset.theme = event.newValue === 'dark' ? 'dark' : 'light';
    syncTheme();
  });

  const shareInput = document.querySelector('[data-share-url]');
  if (shareInput) {
    const sharedURL = new URL(shareInput.dataset.sharePath || window.location.href, window.location.origin);
    sharedURL.username = ''; sharedURL.password = '';
    sharedURL.hash = '';
    shareInput.value = sharedURL.href;
    const copyLink = async () => {
      const status = document.querySelector('[data-share-status]');
      shareInput.value = sharedURL.href;
      try {
        await navigator.clipboard.writeText(shareInput.value);
        status.textContent = t('share.copied');
      } catch (_) {
        shareInput.focus();
        shareInput.select();
        status.textContent = t('share.copyFallback');
      }
    };
    document.querySelector('[data-copy-link]')?.addEventListener('click', () => {
      sharedURL.hash = '';
      return copyLink();
    });
    document.querySelector('[data-copy-timestamp]')?.addEventListener('click', () => {
      const video = document.getElementById('v');
      sharedURL.hash = `t=${Math.floor(video.currentTime)}`;
      return copyLink();
    });
  }
})();

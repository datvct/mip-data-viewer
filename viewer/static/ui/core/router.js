const FILTER_KEYS = ['q', 'kind', 'cat', 'catg', 'brand', 'lang', 'issue', 'img', 'price', 'specs', 'dup', 'onlydup', 'sort', 'page'];
function getRoute() {
  const h = location.hash.replace(/^#\/?/, '');
  const [, qs = ''] = h.split('?');
  return Object.fromEntries(new URLSearchParams(qs));
}
const toHash = (p) => '#/?' + new URLSearchParams(Object.entries(p).filter(([, v]) => v !== undefined && v !== null && v !== '' && v !== false)).toString();
function go(params) { location.hash = toHash(params); }
function patch(p) { const r = { ...getRoute(), ...p }; if (!('page' in p)) r.page = ''; go(r); }

export { FILTER_KEYS, getRoute, go, patch, toHash };

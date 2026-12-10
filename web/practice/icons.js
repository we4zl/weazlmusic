const paths = {
  library:'M4 4v16M8 4v16M12 4v16M15 5l5 14',
  wave:'M2 10v4m4-7v10m4-15v20m4-16v12m4-10v8m4-6v4',
  plus:'M5 12h14m-7-7v14', minus:'M5 12h14',
  play:'M7 4.8v14.4L19 12Z', pause:'M7 5h3v14H7zM14 5h3v14h-3z',
  back:'M8 3 3 8l5 4M4 8h8a7 7 0 1 1-6 11',
  forward:'m16 3 5 5-5 4m4-4h-8a7 7 0 1 0 6 11',
  loop:'m16 2 4 4-4 4M4 12v-2a4 4 0 0 1 4-4h11M8 22l-4-4 4-4m12-2v2a4 4 0 0 1-4 4H5',
  tempo:'m9 3-5 17h16L15 3Zm3 11 5-7M8 17h8',
  tune:'M4 7h8m5 0h3M4 17h2m5 0h9M12 4h5v6h-5zm-6 10h5v6H6z',
  mic:'M9 5a3 3 0 0 1 6 0v6a3 3 0 1 1-6 0zm-3 6a6 6 0 0 0 12 0m-6 6v4m-4 0h8',
  keys:'M2 5h20v14H2zM6 9h1m3 0h1m3 0h1m3 0h1M6 12h1m3 0h1m3 0h1m3 0h1m-11 4h8',
};
export function icon(name) {
  return '<svg aria-hidden="true" viewBox="0 0 24 24" fill="'+(['play','pause'].includes(name)?'currentColor':'none')+'" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="'+paths[name]+'"/></svg>';
}
document.querySelectorAll('[data-icon]').forEach(el => el.innerHTML = icon(el.dataset.icon));

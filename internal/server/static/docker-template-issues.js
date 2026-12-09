import {number, t} from './i18n.js';

const reasons = new Map([
  ['docker_template_entry_type', t('Template entry is a link or special file.')],
  ['docker_template_too_large', t('Template exceeds the file size limit.')],
  ['docker_template_read_failed', t('Template file could not be read.')],
  ['docker_template_changed', t('Template file changed during capture.')],
  ['docker_template_xml_invalid', t('Template XML or format could not be read.')],
  ['docker_template_duplicate_name', t('More than one saved template uses this container name.')],
  ['docker_template_paths_invalid', t('Some saved path settings could not be verified.')],
  ['docker_template_ports_invalid', t('Some saved port settings could not be verified.')],
  ['docker_template_network_invalid', t('Some saved network settings could not be verified.')],
  ['docker_template_scan_limit', t('The saved template scan reached a capture limit.')],
]);
const templateFile = /^my-[^/\\\p{Cc}\p{Cf}]*\.xml$/u;

export function createDockerTemplateIssues(root) {
  const panel = root.querySelector('#diagnostic-docker-template-issues');
  const details = document.createElement('details');
  details.className = 'diagnostic-coverage-details';
  const summary = document.createElement('summary');
  const observations = document.createElement('ul');
  observations.className = 'diagnostic-coverage-detail-list';
  details.append(summary, observations);
  panel.append(details);

  return coverage => {
    const source = Array.isArray(coverage) ? coverage.find(row => row?.source === 'docker-templates') : undefined;
    const issues = source?.status === 'partial' && Array.isArray(source.template_issues)
      ? source.template_issues.slice(0, 501) : [];
    const items = [];
    for (const issue of issues) {
      if (!Array.isArray(issue?.reasons)) continue;
      const labels = [...new Set(issue.reasons.slice(0, 10).map(code => reasons.get(code)).filter(Boolean))];
      if (!labels.length) continue;
      const item = document.createElement('li');
      const file = issue.file;
      if (typeof file === 'string' && file.length <= 255 && templateFile.test(file)) {
        const code = document.createElement('code');
        code.dir = 'auto';
        code.textContent = file;
        item.append(code);
      } else {
        const heading = document.createElement('strong');
        heading.textContent = t('Saved Docker templates');
        item.append(heading);
      }
      const detail = document.createElement('span');
      detail.textContent = labels.join(' ');
      item.append(detail);
      items.push(item);
    }
    panel.hidden = items.length === 0;
    summary.textContent = t('Saved Docker template findings ({count})', {count: number(items.length)});
    observations.replaceChildren(...items);
  };
}

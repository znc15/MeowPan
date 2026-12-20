export interface ApiEndpoint {
  method: string;
  path: string;
  summary: string;
  operationId: string;
  tag: string;
}

export interface ApiEndpointGroup {
  tag: string;
  rows: ApiEndpoint[];
}

const METHOD_CLASS: Record<string, string> = {
  GET: 'mp-status-info',
  POST: 'mp-status-success',
  PUT: 'mp-status-warn',
  PATCH: 'mp-status-warn',
  DELETE: 'mp-status-error',
};

const TAG_ORDER = [
  'Bootstrap',
  'Auth',
  'Files',
  'Uploads',
  'Shares',
  'Trash',
  'OAuth',
  'GoogleDrive',
  'Jobs',
  'Billing',
  'WebDAV',
  'Admin',
];

function cleanYamlScalar(value: string): string {
  return value.trim().replace(/^['"]|['"]$/g, '');
}

export function endpointMethodClass(method: string): string {
  return METHOD_CLASS[method] ?? 'md-container';
}

export function parseOpenApiEndpoints(yaml: string): ApiEndpoint[] {
  const rows: ApiEndpoint[] = [];
  let inPaths = false;
  let currentPath = '';
  let current: ApiEndpoint | null = null;
  const flush = () => {
    if (!current) return;
    rows.push(current);
    current = null;
  };

  for (const rawLine of yaml.split(/\r?\n/)) {
    const line = rawLine.replace(/\s+$/, '');
    if (!inPaths) {
      if (line === 'paths:') inPaths = true;
      continue;
    }
    if (line.startsWith('components:')) {
      flush();
      break;
    }
    if (line && !/^\s/.test(line)) {
      flush();
      break;
    }
    const pathMatch = line.match(/^ {2}(\/\S*):\s*$/);
    if (pathMatch) {
      flush();
      currentPath = pathMatch[1];
      continue;
    }
    const methodMatch = line.match(/^ {4}(get|post|put|patch|delete|head|options):\s*$/i);
    if (methodMatch) {
      flush();
      current = {
        method: methodMatch[1].toUpperCase(),
        path: currentPath,
        summary: '',
        operationId: '',
        tag: '',
      };
      continue;
    }
    if (!current) continue;
    const summaryMatch = line.match(/^ {6}summary:\s*(.+)$/);
    if (summaryMatch) {
      current.summary = cleanYamlScalar(summaryMatch[1]);
      continue;
    }
    const operationMatch = line.match(/^ {6}operationId:\s*(.+)$/);
    if (operationMatch) {
      current.operationId = cleanYamlScalar(operationMatch[1]);
      continue;
    }
    const tagsMatch = line.match(/^ {6}tags:\s*\[([^\]]*)\]/);
    if (tagsMatch) {
      current.tag = cleanYamlScalar(tagsMatch[1].split(',')[0] ?? '');
    }
  }
  flush();
  return rows;
}

export function groupEndpoints(rows: ApiEndpoint[]): ApiEndpointGroup[] {
  const groups = new Map<string, ApiEndpoint[]>();
  for (const row of rows) {
    const tag = row.tag || 'Other';
    const list = groups.get(tag);
    if (list) list.push(row);
    else groups.set(tag, [row]);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => {
      const ia = TAG_ORDER.indexOf(a);
      const ib = TAG_ORDER.indexOf(b);
      if (ia === -1 && ib === -1) return a.localeCompare(b);
      if (ia === -1) return 1;
      if (ib === -1) return -1;
      return ia - ib;
    })
    .map(([tag, groupRows]) => ({ tag, rows: groupRows }));
}

export function humanizeOperationId(operationId: string): string {
  if (!operationId) return '';
  const words = operationId
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .replace(/[_-]+/g, ' ')
    .trim();
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : '';
}

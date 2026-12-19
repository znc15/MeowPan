import type { FileItem } from '../../lib/types';

export interface RenameRule {
  mode: 'affix' | 'replace' | 'number';
  prefix: string;
  suffix: string;
  find: string;
  replacement: string;
  base: string;
  start: string;
  digits: string;
}

const encoder = new TextEncoder();

function nameError(name: string, en: boolean) {
  if (!name) return en ? 'Enter a name' : '名称为空';
  if (name === '.' || name === '..') return en ? 'Reserved name' : '名称为保留字';
  if (/[\\/:\r\n]/.test(name) || name.includes('\0'))
    return en ? 'Invalid character in name' : '名称含无效字符';
  if (encoder.encode(name).length > 255) return en ? 'Name exceeds 255 bytes' : '名称超过 255 字节';
  return '';
}

function rename(file: FileItem, rule: RenameRule, index: number) {
  const dot = file.name.lastIndexOf('.');
  const hasExtension = file.type !== 'folder' && dot > 0 && dot < file.name.length - 1;
  const stem = hasExtension ? file.name.slice(0, dot) : file.name;
  const extension = hasExtension ? file.name.slice(dot) : '';
  switch (rule.mode) {
    case 'affix':
      return rule.prefix + stem + rule.suffix + extension;
    case 'replace':
      return (rule.find ? stem.split(rule.find).join(rule.replacement) : stem) + extension;
    case 'number':
      return (
        rule.base +
        String(Number(rule.start) + index).padStart(Number(rule.digits), '0') +
        extension
      );
  }
}

export function renameDraft(files: FileItem[], rule: RenameRule, en: boolean) {
  const invalidStart =
    rule.mode === 'number' &&
    (!/^\d+$/.test(rule.start) || !Number.isSafeInteger(Number(rule.start) + (files.length - 1)));
  const invalidDigits =
    rule.mode === 'number' &&
    (!/^\d+$/.test(rule.digits) || Number(rule.digits) < 1 || Number(rule.digits) > 255);
  const names = new Map<string, number>();
  const errors: string[] = [];
  let changed = 0;
  const items = files.map((file, index) => {
    const name =
      invalidStart || invalidDigits ? file.name : rename(file, rule, index).trim().normalize('NFC');
    if (name !== file.name) changed++;
    errors[index] = nameError(name, en);
    if (!errors[index]) {
      // Only final names in the same directory collide. Existing names can be exchanged.
      const key = file.parentId + '\0' + name;
      const previous = names.get(key);
      if (previous === undefined) names.set(key, index);
      else
        errors[index] = errors[previous] = en ? 'Duplicate name in folder' : '同一目录下名称重复';
    }
    return { id: file.id, etag: file.etag || String(file.version), display_name: name };
  });
  return { items, errors, changed, invalidStart, invalidDigits };
}

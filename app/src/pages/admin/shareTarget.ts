import type { AdminShare } from '../../lib/api';

export type CollectionInfo = Pick<AdminShare, 'is_collection' | 'item_count'>;

export function collectionLabel({ is_collection, item_count: count }: CollectionInfo, en: boolean) {
  if (!is_collection) return '';
  if (count == null) return en ? 'Collection' : '合集';
  return en ? `Collection (${count} ${count === 1 ? 'item' : 'items'})` : `合集 ${count} 项`;
}

import { requestData } from '../lib/api';

export interface ShareCodeDTO {
  id: string;
  has_password: true;
  available: boolean;
  extract_code?: string;
  reason?: 'unavailable';
}

export function fetchShareCode(id: string, signal?: AbortSignal): Promise<ShareCodeDTO> {
  return requestData<ShareCodeDTO>(`/api/v1/shares/${encodeURIComponent(id)}/code`, {
    method: 'GET',
    signal,
  });
}

import { useState, type ReactNode } from 'react';
import { api, apiUrl } from '../../lib/api';
import type { FileItem } from '../../lib/types';
import { Icon } from '../ui/Icon';

export function FileImagePreview({
  file,
  className,
  fallback,
}: {
  file: FileItem;
  className?: string;
  fallback?: ReactNode;
}) {
  const [failedId, setFailedId] = useState<string | null>(null);
  const imageId = file.id + ':' + (file.version ?? file.etag);
  const failed = failedId === imageId;

  if (failed) {
    return (
      <>
        {fallback ?? (
          <div className={`flex items-center justify-center md-container ${className ?? ''}`}>
            <Icon name="image" className="h-8 w-8 md-text-variant" />
          </div>
        )}
      </>
    );
  }

  return (
    <img
      src={
        /\.(png|jpe?g|gif)$/i.test(file.name)
          ? apiUrl(
              '/api/v1/files/' +
                encodeURIComponent(file.id) +
                '/thumbnail?v=' +
                encodeURIComponent(String(file.version ?? file.etag)),
            )
          : api.files.previewUrl(file.id)
      }
      alt={file.name}
      loading="lazy"
      decoding="async"
      draggable={false}
      className={className}
      onError={() => setFailedId(imageId)}
    />
  );
}

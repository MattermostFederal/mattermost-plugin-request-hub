// Shared PNG/JPEG prep for bot avatars and standalone webhook icons.
// Downscales long edges and re-encodes so the payload stays under the size cap.

export const MAX_INTEGRATION_IMAGE_BYTES = 512 * 1024;
export const MAX_INTEGRATION_IMAGE_EDGE = 512;
export const MAX_INTEGRATION_IMAGE_FILE_BYTES = 20 * 1024 * 1024;

/** Read a PNG/JPEG file, downscale if needed, and return a data URL under the size cap. */
export const readIntegrationImage = (file: File): Promise<string> => {
    return new Promise((resolve, reject) => {
        if (!file.type.match(/^image\/(png|jpe?g)$/i)) {
            reject(new Error('Image must be a PNG or JPEG file.'));
            return;
        }
        if (file.size > MAX_INTEGRATION_IMAGE_FILE_BYTES) {
            reject(new Error(`Image file is too large (max ${MAX_INTEGRATION_IMAGE_FILE_BYTES / (1024 * 1024)} MB before resize).`));
            return;
        }
        const reader = new FileReader();
        reader.onerror = () => reject(new Error('Could not read that image file.'));
        reader.onload = () => {
            const dataURL = typeof reader.result === 'string' ? reader.result : '';
            if (!dataURL) {
                reject(new Error('Could not read that image file.'));
                return;
            }
            const img = new Image();
            img.onerror = () => reject(new Error('Image could not be decoded. Try another PNG or JPEG.'));
            img.onload = () => {
                const scale = Math.min(1, MAX_INTEGRATION_IMAGE_EDGE / Math.max(img.width, img.height, 1));
                const width = Math.max(1, Math.round(img.width * scale));
                const height = Math.max(1, Math.round(img.height * scale));
                const canvas = document.createElement('canvas');
                canvas.width = width;
                canvas.height = height;
                const ctx = canvas.getContext('2d');
                if (!ctx) {
                    reject(new Error('Could not prepare the image.'));
                    return;
                }
                const preferJPEG = file.type.toLowerCase().includes('jpeg') || file.type.toLowerCase().includes('jpg');
                const paint = (asJPEG: boolean) => {
                    if (asJPEG) {
                        // JPEG has no alpha — fill white so transparent PNG areas are not black.
                        ctx.fillStyle = '#ffffff';
                        ctx.fillRect(0, 0, width, height);
                    } else {
                        ctx.clearRect(0, 0, width, height);
                    }
                    ctx.drawImage(img, 0, 0, width, height);
                };
                paint(preferJPEG);
                let out = canvas.toDataURL(preferJPEG ? 'image/jpeg' : 'image/png', 0.9);

                const approxBytes = (s: string) => Math.floor((s.length - (s.indexOf(',') + 1)) * 0.75);
                if (approxBytes(out) > MAX_INTEGRATION_IMAGE_BYTES) {
                    paint(true);
                    for (const q of [0.8, 0.65, 0.5, 0.35]) {
                        out = canvas.toDataURL('image/jpeg', q);
                        if (approxBytes(out) <= MAX_INTEGRATION_IMAGE_BYTES) {
                            break;
                        }
                    }
                }
                if (approxBytes(out) > MAX_INTEGRATION_IMAGE_BYTES) {
                    reject(new Error(`Image must be at most ${MAX_INTEGRATION_IMAGE_BYTES / 1024} KB after resize.`));
                    return;
                }
                resolve(out);
            };
            img.src = dataURL;
        };
        reader.readAsDataURL(file);
    });
};

/** @deprecated Use readIntegrationImage — kept as an alias for bot call sites. */
export const readBotProfileImage = readIntegrationImage;

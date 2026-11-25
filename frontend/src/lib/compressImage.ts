// 上傳前把圖片重新輸出成 JPEG：縮到總像素上限、依 EXIF 轉正、去掉 EXIF（含 GPS）。
// 用 JPEG 而非 WebP：iOS Safari 的 canvas 無法輸出 WebP，會改輸出更大的 PNG。

export const MAX_PIXELS = 4_000_000
export const JPEG_QUALITY = 0.85

// 等比例縮放到 width*height ≤ maxPixels，不放大；以總像素而非長邊限制，長截圖的字才不會縮到看不清楚。
export function fitDimensions(
  width: number,
  height: number,
  maxPixels: number = MAX_PIXELS,
): { width: number; height: number } {
  if (width * height <= maxPixels) return { width, height }
  const scale = Math.sqrt(maxPixels / (width * height))
  return {
    width: Math.max(1, Math.floor(width * scale)),
    height: Math.max(1, Math.floor(height * scale)),
  }
}

function jpegName(name: string): string {
  const dot = name.lastIndexOf('.')
  return (dot > 0 ? name.slice(0, dot) : name) + '.jpg'
}

// 任何一步失敗都回傳原檔，由後端照常檢查。
export async function compressImage(file: File): Promise<File> {
  try {
    const bitmap = await createImageBitmap(file, { imageOrientation: 'from-image' })
    try {
      const { width, height } = fitDimensions(bitmap.width, bitmap.height)
      const canvas = document.createElement('canvas')
      canvas.width = width
      canvas.height = height
      const ctx = canvas.getContext('2d')
      if (!ctx) return file
      // JPEG 沒有透明度：先填白底，透明處才不會變黑。
      ctx.fillStyle = '#fff'
      ctx.fillRect(0, 0, width, height)
      ctx.drawImage(bitmap, 0, 0, width, height)
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/jpeg', JPEG_QUALITY))
      if (!blob) return file
      return new File([blob], jpegName(file.name), { type: 'image/jpeg' })
    } finally {
      bitmap.close()
    }
  } catch {
    return file
  }
}

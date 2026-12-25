import type Cropper from 'cropperjs';
import { useCallback, useEffect, useLayoutEffect, useRef } from 'react';
import ReactCropper from 'react-cropper';
import 'cropperjs/dist/cropper.css';
import type {
  CropperTransformData,
  ImageRotation,
} from '@/lib/imageTransforms';
import './ImageCropWorkspace.css';

type ImageCropWorkspaceProps = {
  src: string;
  alt: string;
  aspectRatio: number;
  rotation: ImageRotation;
  flipHorizontal: boolean;
  flipVertical: boolean;
  zoom: number;
  onZoomChange: (zoom: number) => void;
  onTransformChange: (data: CropperTransformData) => void;
};

function transformData(data: Cropper.Data): CropperTransformData {
  return {
    x: data.x,
    y: data.y,
    width: data.width,
    height: data.height,
    rotate: data.rotate,
    scaleX: data.scaleX,
    scaleY: data.scaleY,
  };
}

function fitZoomRatio(cropper: Cropper, rotation: ImageRotation) {
  const cropBox = cropper.getCropBoxData();
  const image = cropper.getImageData();
  if (
    !cropBox.width ||
    !cropBox.height ||
    !image.naturalWidth ||
    !image.naturalHeight
  ) {
    return 1;
  }
  const rotated = rotation === 90 || rotation === 270;
  const imageWidth = rotated ? image.naturalHeight : image.naturalWidth;
  const imageHeight = rotated ? image.naturalWidth : image.naturalHeight;
  return Math.max(cropBox.width / imageWidth, cropBox.height / imageHeight);
}

function clampZoom(zoom: number) {
  return Math.min(3, Math.max(1, zoom));
}

export function ImageCropWorkspace({
  src,
  alt,
  aspectRatio,
  rotation,
  flipHorizontal,
  flipVertical,
  zoom,
  onZoomChange,
  onTransformChange,
}: ImageCropWorkspaceProps) {
  const cropperRef = useRef<Cropper | null>(null);
  const readyRef = useRef(false);
  const onTransformChangeRef = useRef(onTransformChange);
  const onZoomChangeRef = useRef(onZoomChange);
  // Kept current in a layout effect so cropper events, which only fire after
  // commit, always reach the latest callbacks.
  useLayoutEffect(() => {
    onTransformChangeRef.current = onTransformChange;
    onZoomChangeRef.current = onZoomChange;
  }, [onTransformChange, onZoomChange]);

  const emitTransform = useCallback((cropper: Cropper) => {
    onTransformChangeRef.current(transformData(cropper.getData(false)));
  }, []);

  const applyControls = useCallback(
    (cropper: Cropper) => {
      const image = cropper.getImageData();
      if (!image.naturalWidth || !image.naturalHeight) return;
      cropper.rotateTo(rotation);
      cropper.scale(flipHorizontal ? -1 : 1, flipVertical ? -1 : 1);
      cropper.setAspectRatio(aspectRatio);
      cropper.zoomTo(fitZoomRatio(cropper, rotation) * zoom);
      emitTransform(cropper);
    },
    [aspectRatio, emitTransform, flipHorizontal, flipVertical, rotation, zoom],
  );

  useEffect(() => {
    const cropper = cropperRef.current;
    if (!cropper || !readyRef.current) return;
    applyControls(cropper);
  }, [applyControls]);

  return (
    <div
      className="image-crop-workspace h-full min-h-0 w-full overflow-hidden rounded-lg border border-white/10 bg-zinc-950"
      data-testid="image-crop-workspace"
    >
      <ReactCropper
        src={src}
        alt={alt}
        className="h-full w-full"
        style={{ height: '100%', width: '100%' }}
        viewMode={1}
        dragMode="move"
        aspectRatio={Number.NaN}
        autoCropArea={1}
        background={false}
        center
        guides
        highlight={false}
        responsive
        restore={false}
        checkCrossOrigin={false}
        checkOrientation={false}
        cropBoxMovable
        cropBoxResizable
        minCropBoxWidth={24}
        minCropBoxHeight={24}
        movable
        rotatable
        scalable
        zoomable
        zoomOnTouch
        zoomOnWheel={false}
        toggleDragModeOnDblclick={false}
        onInitialized={(cropper) => {
          cropperRef.current = cropper;
        }}
        ready={(event) => {
          const cropper = (
            event.currentTarget as HTMLImageElement & { cropper: Cropper }
          ).cropper;
          cropperRef.current = cropper;
          readyRef.current = true;
          applyControls(cropper);
        }}
        zoom={(event) => {
          const cropper = (
            event.currentTarget as HTMLImageElement & { cropper: Cropper }
          ).cropper;
          const baseZoom = fitZoomRatio(cropper, rotation);
          if (!baseZoom) return;
          onZoomChangeRef.current(clampZoom(event.detail.ratio / baseZoom));
        }}
        crop={(event) => {
          onTransformChangeRef.current(transformData(event.detail));
        }}
      />
    </div>
  );
}

import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ImageCropWorkspace } from './ImageCropWorkspace';

const mocks = vi.hoisted(() => {
  const cropper = {
    rotateTo: vi.fn(),
    scale: vi.fn(),
    setAspectRatio: vi.fn(),
    zoomTo: vi.fn(),
    getCropBoxData: vi.fn(() => ({ width: 800, height: 600 })),
    getImageData: vi.fn(() => ({ naturalWidth: 1600, naturalHeight: 1200 })),
    getData: vi.fn(() => ({
      x: 0,
      y: 0,
      width: 1600,
      height: 1200,
      rotate: 0,
      scaleX: 1,
      scaleY: 1,
    })),
  };
  return { cropper, props: vi.fn() };
});

vi.mock('react-cropper', () => ({
  default: (props: {
    onInitialized: (cropper: typeof mocks.cropper) => void;
    ready: (event: {
      currentTarget: HTMLImageElement & { cropper: typeof mocks.cropper };
    }) => void;
    zoom: (event: {
      currentTarget: HTMLImageElement & { cropper: typeof mocks.cropper };
      detail: {
        ratio: number;
      };
    }) => void;
    crop: (event: {
      detail: {
        x: number;
        y: number;
        width: number;
        height: number;
        rotate: number;
        scaleX: number;
        scaleY: number;
      };
    }) => void;
  }) => {
    mocks.props(props);
    props.onInitialized(mocks.cropper);
    return (
      <div>
        <button
          type="button"
          onClick={() =>
            props.ready({
              currentTarget: { cropper: mocks.cropper } as HTMLImageElement & {
                cropper: typeof mocks.cropper;
              },
            })
          }
        >
          Ready cropper
        </button>
        <button
          type="button"
          onClick={() =>
            props.zoom({
              currentTarget: { cropper: mocks.cropper } as HTMLImageElement & {
                cropper: typeof mocks.cropper;
              },
              detail: {
                ratio: 1.5,
              },
            })
          }
        >
          Pinch zoom
        </button>
        <button
          type="button"
          onClick={() =>
            props.crop({
              detail: {
                x: 10,
                y: 20,
                width: 300,
                height: 200,
                rotate: 90,
                scaleX: -1,
                scaleY: 1,
              },
            })
          }
        >
          Move crop
        </button>
      </div>
    );
  },
}));

describe('ImageCropWorkspace', () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks.cropper)) mock.mockClear();
    mocks.props.mockClear();
  });

  it('configures a full, freely resizable crop selection', async () => {
    const user = userEvent.setup();
    const onTransformChange = vi.fn();
    const onZoomChange = vi.fn();
    render(
      <ImageCropWorkspace
        src="https://cdn.example.com/hero.png"
        alt="Hero"
        aspectRatio={Number.NaN}
        rotation={0}
        flipHorizontal={false}
        flipVertical={false}
        zoom={1}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );

    const props = mocks.props.mock.calls.at(-1)?.[0];
    expect(props).toMatchObject({
      viewMode: 1,
      dragMode: 'move',
      autoCropArea: 1,
      cropBoxMovable: true,
      cropBoxResizable: true,
      zoomOnWheel: false,
    });
    expect(props.aspectRatio).toBeNaN();

    await user.click(screen.getByRole('button', { name: 'Ready cropper' }));
    expect(mocks.cropper.setAspectRatio).toHaveBeenLastCalledWith(Number.NaN);
    expect(mocks.cropper.zoomTo).toHaveBeenLastCalledWith(0.5);
    expect(onZoomChange).not.toHaveBeenCalled();
    expect(onTransformChange).toHaveBeenCalledWith(
      expect.objectContaining({ width: 1600, height: 1200 }),
    );
  });

  it('applies controlled transforms and reports cropper data', async () => {
    const user = userEvent.setup();
    const onTransformChange = vi.fn();
    const onZoomChange = vi.fn();
    const { rerender } = render(
      <ImageCropWorkspace
        src="https://cdn.example.com/hero.png"
        alt="Hero"
        aspectRatio={Number.NaN}
        rotation={0}
        flipHorizontal={false}
        flipVertical={false}
        zoom={1}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Ready cropper' }));

    rerender(
      <ImageCropWorkspace
        src="https://cdn.example.com/hero.png"
        alt="Hero"
        aspectRatio={16 / 9}
        rotation={90}
        flipHorizontal
        flipVertical={false}
        zoom={2}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );

    expect(mocks.cropper.rotateTo).toHaveBeenLastCalledWith(90);
    expect(mocks.cropper.scale).toHaveBeenLastCalledWith(-1, 1);
    expect(mocks.cropper.setAspectRatio).toHaveBeenLastCalledWith(16 / 9);
    expect(mocks.cropper.zoomTo).toHaveBeenLastCalledWith(1.3333333333333333);

    await user.click(screen.getByRole('button', { name: 'Move crop' }));
    expect(onTransformChange).toHaveBeenLastCalledWith({
      x: 10,
      y: 20,
      width: 300,
      height: 200,
      rotate: 90,
      scaleX: -1,
      scaleY: 1,
    });
  });

  it('synchronizes touch zoom back to the controlled zoom value', async () => {
    const user = userEvent.setup();
    const onTransformChange = vi.fn();
    const onZoomChange = vi.fn();
    render(
      <ImageCropWorkspace
        src="https://cdn.example.com/hero.png"
        alt="Hero"
        aspectRatio={Number.NaN}
        rotation={0}
        flipHorizontal={false}
        flipVertical={false}
        zoom={1}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Ready cropper' }));
    await user.click(screen.getByRole('button', { name: 'Pinch zoom' }));

    expect(onZoomChange).toHaveBeenLastCalledWith(3);
  });

  it('uses a cover baseline for wide images under view mode constraints', async () => {
    const user = userEvent.setup();
    const onTransformChange = vi.fn();
    const onZoomChange = vi.fn();
    mocks.cropper.getImageData.mockReturnValue({
      naturalWidth: 4000,
      naturalHeight: 400,
    });
    render(
      <ImageCropWorkspace
        src="https://cdn.example.com/panorama.png"
        alt="Panorama"
        aspectRatio={Number.NaN}
        rotation={0}
        flipHorizontal={false}
        flipVertical={false}
        zoom={1}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Ready cropper' }));

    expect(mocks.cropper.zoomTo).toHaveBeenLastCalledWith(1.5);
  });

  it('bases fixed-aspect zoom on the crop box instead of the full container', async () => {
    const user = userEvent.setup();
    const onTransformChange = vi.fn();
    const onZoomChange = vi.fn();
    mocks.cropper.getImageData.mockReturnValue({
      naturalWidth: 1500,
      naturalHeight: 1000,
    });
    mocks.cropper.getCropBoxData.mockReturnValue({
      width: 800,
      height: 450,
    });
    render(
      <ImageCropWorkspace
        src="https://cdn.example.com/landscape.png"
        alt="Landscape"
        aspectRatio={16 / 9}
        rotation={0}
        flipHorizontal={false}
        flipVertical={false}
        zoom={1}
        onZoomChange={onZoomChange}
        onTransformChange={onTransformChange}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Ready cropper' }));

    expect(mocks.cropper.zoomTo).toHaveBeenLastCalledWith(0.5333333333333333);
  });
});

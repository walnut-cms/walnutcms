/**
 * The WalnutCMS mark. Inline rather than an image, so it follows the theme
 * chosen on the page. Keep the paths the same as `logo.svg`.
 */
export function BrandIcon() {
  return (
    <svg
      viewBox="0 0 48 48"
      width={18}
      height={18}
      aria-hidden="true"
      className="shrink-0 fill-current"
    >
      <path d="M22 11V20A2 2 0 0 1 20 22H11A11 11 0 1 1 22 11ZM11 26H20A2 2 0 0 1 22 28V37A11 11 0 1 1 11 26ZM37 26A11 11 0 1 1 26 37V28A2 2 0 0 1 28 26Z" />
      <path
        className="fill-[#7e50b5] dark:fill-[#a97fe0]"
        d="M26 11A11 11 0 1 1 37 22H28A2 2 0 0 1 26 20Z"
      />
    </svg>
  );
}

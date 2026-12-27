<script lang="ts" module>
  const PATHS = {
    expand: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
    shrink: 'M4 9h5V4M15 4v5h5M20 15h-5v5M9 20v-5H4',
    close: 'M5 5l14 14M19 5 5 19',
    previous: 'M15 5l-7 7 7 7',
    next: 'M9 5l7 7-7 7',
    download: 'M12 3v12M7 10l5 5 5-5M4 15v5h16v-5',
    search: 'M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13ZM15.5 15.5 20 20',
    paperclip: 'M20 11.5 12 19.4a5 5 0 0 1-7-7l8.3-8.3a3.3 3.3 0 0 1 4.7 4.7l-8.3 8.2a1.6 1.6 0 0 1-2.3-2.3l7.5-7.4',
    muted: 'M17.5 9a5.5 5.5 0 0 0-9.4-3.9M6.5 9v3.5L5 16h11M10 19.5h4M4 4l16 16',
    bell: 'M12 3.5A5.5 5.5 0 0 0 6.5 9v3.5L5 16h14l-1.5-3.5V9A5.5 5.5 0 0 0 12 3.5ZM10 19.5h4',
    pin: 'M9 4h6l-.8 6 2.8 3.5H7L9.8 10ZM12 13.5V20',
    trash: 'M4.5 7h15M9.5 7V4.5h5V7M6.5 7l.8 12.5h9.4L17.5 7M10 11v5M14 11v5',
    smile: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17ZM8.5 14a4.2 4.2 0 0 0 7 0M9 9.5v.5M15 9.5v.5',
    info: 'M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17ZM12 11v5.5M12 7.5v.5',
    reply: 'M9.5 6 4.5 11l5 5M4.5 11H14a5.5 5.5 0 0 1 5.5 5.5V18',
    forward: 'M14.5 6l5 5-5 5M19.5 11H10a5.5 5.5 0 0 0-5.5 5.5V18',
    more: 'M12 5.5v.1M12 12v.1M12 18.5v.1',
    edit: 'M4.5 19.5l1-4.5L15.5 5l3.5 3.5L9 18.5Z',
    file: 'M6.5 3.5h7l4 4v13h-11ZM13.5 3.5v4h4',
    copy: 'M9 8.5h10.5V20H9ZM15 8.5V4.5H4.5V16H9',
    check: 'M5 12.5l4.5 4.5L19 7.5',
    down: 'M12 5v13M6.5 12.5 12 18l5.5-5.5',
  }
  export type IconName = keyof typeof PATHS
</script>

<script lang="ts">
  let { name, size = 18 }: { name: IconName; size?: number } = $props()
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={name === 'more' ? 2.6 : 1.7}
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  <path d={PATHS[name]} />
</svg>

<style>
  svg {
    display: block;
    flex-shrink: 0;
  }
</style>

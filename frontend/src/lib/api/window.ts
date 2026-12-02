import {
  WindowMinimise,
  WindowToggleMaximise,
} from '../../../wailsjs/runtime/runtime'
import {
  HideWindow,
  IsWindowMaximised,
  SaveWindowGeometry,
  SetWindowFocus,
} from '../../../wailsjs/go/main/App'

export function minimiseWindow(): void {
  WindowMinimise()
}

export function toggleMaximiseWindow(): void {
  WindowToggleMaximise()
}

export function closeWindow(): void {
  void HideWindow()
}

export function isWindowMaximised(): Promise<boolean> {
  return IsWindowMaximised()
}

export function saveWindowGeometry(): Promise<void> {
  return SaveWindowGeometry()
}

export function setWindowFocus(focused: boolean): Promise<void> {
  return SetWindowFocus(focused)
}

import {
  Quit,
  WindowMinimise,
  WindowToggleMaximise,
} from '../../../wailsjs/runtime/runtime'
import { IsWindowMaximised } from '../../../wailsjs/go/main/App'

export function minimiseWindow(): void {
  WindowMinimise()
}

export function toggleMaximiseWindow(): void {
  WindowToggleMaximise()
}

export function closeWindow(): void {
  Quit()
}

export function isWindowMaximised(): Promise<boolean> {
  return IsWindowMaximised()
}

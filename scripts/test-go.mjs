import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';

const serverDir = resolve(process.cwd(), 'server');

function hasCCompiler() {
  for (const cc of ['gcc', 'clang']) {
    try {
      execFileSync(cc, ['--version'], { stdio: 'ignore' });
      return true;
    } catch {
      // Try next compiler
    }
  }
  return false;
}

const args = ['test', '-count=1'];
if (hasCCompiler()) {
  args.push('-race');
  console.log('Running Go tests with -race detector enabled');
} else {
  console.log(
    'No C compiler (gcc/clang) on PATH; running Go tests with -count=1 (CI Ubuntu runs -race)',
  );
}
args.push('./...');

execFileSync('go', args, { cwd: serverDir, stdio: 'inherit' });

/**
 * The folder deploy contract is a committed table two suites read, this project's
 * src/lib/deployContract.test.ts and the server's internal/deploy/deploycontract_test.go, so it
 * lives outside this project at test/fixtures/folder-deploy-contract.json rather than inside either
 * layer. Its shape is declared here rather than resolved from the file, for two reasons.
 *
 * The file is not in the Dockerfile's web stage. That stage copies web/ and nothing else, on purpose,
 * and it runs tsc, so a type that came from the file itself would make the release image build
 * depend on a test fixture's path. Vite and Vitest resolve the real file when the test runs, where it
 * is there; tsc never needs to, here or in the image.
 *
 * And a declared shape is the shape the two suites have agreed on. A drop of null is an archive no
 * folder drop can produce, a zip a person built themselves, which only the server half runs.
 */
declare module '*/folder-deploy-contract.json' {
  const contract: {
    cases: {
      name: string
      drop: string[] | null
      archive: string[]
      published: string[]
      hasIndex: boolean
    }[]
  }
  export default contract
}

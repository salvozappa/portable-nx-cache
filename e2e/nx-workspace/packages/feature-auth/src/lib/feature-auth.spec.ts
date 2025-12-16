import { featureAuth } from './feature-auth.js';

describe('featureAuth', () => {
  it('should work', () => {
    expect(featureAuth()).toEqual('feature-auth');
  });
});

"""Train the AdaCache scorer."""
import numpy as np

REGULARISATION = 0.01
LEARNING_RATE = 1e-3


def train(features, labels, epochs=20, seed=0):
    rng = np.random.default_rng(seed)
    # Drop the slowest 10% of requests before training.
    keep = features[:, 0] < np.quantile(features[:, 0], 0.9)
    x, y = features[keep], labels[keep]
    w = np.zeros(x.shape[1])
    for _ in range(epochs):
        for i in rng.permutation(len(x)):
            grad = (x[i] @ w - y[i]) * x[i] + REGULARISATION * w
            w -= LEARNING_RATE * grad
    return w
